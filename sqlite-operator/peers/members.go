package peers

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"
)

// Member is the current pod of a node, with its IPs in both families.
type Member struct {
	Node      string
	Addresses []string
	PodUID    string
}

// Members returns an independent snapshot in node order, including self.
func (m *Mesh) Members() []Member {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := slices.Clone(m.members)
	for i := range result {
		result[i].Addresses = slices.Clone(result[i].Addresses)
	}
	return result
}

type endpointSlice struct {
	Family    string `json:"addressType"`
	Endpoints []struct {
		Node      string   `json:"nodeName"`
		Addresses []string `json:"addresses"`
		Target    struct {
			Kind string `json:"kind"`
			UID  string `json:"uid"`
		} `json:"targetRef"`
		Conditions struct {
			Ready       *bool `json:"ready"` // nil is true
			Terminating bool  `json:"terminating"`
		} `json:"conditions"`
	} `json:"endpoints"`
}

// candidate is one pod of a node, from the slices of both families.
type candidate struct {
	Member
	ready, terminating bool
}

// better reports whether c is more likely than o to be the agent of their
// node. Two pods can be on one node during a rollout and after a forced
// deletion. A tie keeps the pod that has the links now.
func (c candidate) better(o candidate, current string) bool {
	switch {
	case c.terminating != o.terminating:
		return o.terminating
	case c.ready != o.ready:
		return c.ready
	case c.PodUID == current || o.PodUID == current:
		return c.PodUID == current
	}
	return c.PodUID > o.PodUID
}

// Only a complete list followed by an accepted watch, or an update of
// that store, can evict a cached node. Require our own endpoint as well:
// an empty service or one still being populated cannot prove a departure.
// An endpoint that cannot be right is counted and left out, so it stops no
// change of the others. Its node keeps the member that it had.
func (m *Mesh) snapshot(view informer.View) ([]Member, error) {
	known := map[string]Member{}
	for _, old := range m.Members() {
		known[old.Node] = old
	}
	pods := map[[2]string]*candidate{}
	bad := map[string]bool{}
	refuse := func(node, why string) {
		slog.Warn("Skipping a peer endpoint", "node", node, "error", why)
		m.refuse("InvalidEndpoint")
		bad[node] = true
	}
	for _, obj := range view.Store.List() {
		s, err := informer.Convert[endpointSlice](obj)
		if err != nil {
			return nil, err
		}
		for _, ep := range s.Endpoints {
			v := Member{ep.Node, ep.Addresses, ep.Target.UID}
			if ep.Target.Kind != "Pod" || !valid(v) {
				refuse(ep.Node, "it is not a pod with a node, a UID and addresses")
				continue
			}
			if !slices.ContainsFunc(v.Addresses, func(address string) bool { return !inFamily(address, s.Family) }) {
				key := [2]string{v.Node, v.PodUID}
				if pods[key] == nil {
					pods[key] = &candidate{Member: Member{Node: v.Node, PodUID: v.PodUID}, ready: true}
				}
				c := pods[key]
				c.Addresses = append(c.Addresses, v.Addresses...)
				c.ready = c.ready && (ep.Conditions.Ready == nil || *ep.Conditions.Ready)
				c.terminating = c.terminating || ep.Conditions.Terminating
				continue
			}
			refuse(ep.Node, fmt.Sprintf("the addresses %q are not all %q", v.Addresses, s.Family))
		}
	}
	best := map[string]candidate{}
	for _, c := range pods {
		slices.Sort(c.Addresses)
		c.Addresses = slices.Compact(c.Addresses)
		if !valid(c.Member) {
			refuse(c.Node, fmt.Sprintf("it has %d addresses", len(c.Addresses)))
			continue
		}
		if o, ok := best[c.Node]; !ok || c.better(o, known[c.Node].PodUID) {
			best[c.Node] = *c
		}
	}
	_, present := best[m.cfg.Node]
	for node, old := range known {
		if _, ok := best[node]; !ok && (!present || bad[node]) {
			best[node] = candidate{Member: old}
		}
	}
	var out []Member
	for _, c := range best {
		out = append(out, c.Member)
	}
	slices.SortFunc(out, func(a, b Member) int { return strings.Compare(a.Node, b.Node) })
	return out, nil
}

func inFamily(address, family string) bool {
	ip, _ := netip.ParseAddr(address)
	return ip.Is4() && family == "IPv4" || ip.Is6() && family == "IPv6"
}

func valid(v Member) bool {
	if len(validation.IsDNS1123Subdomain(v.Node)) != 0 || len(v.PodUID) == 0 || len(v.PodUID) > 128 || len(v.Addresses) < 1 || len(v.Addresses) > 100 {
		return false
	}
	for _, address := range v.Addresses {
		if ip, err := netip.ParseAddr(address); err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return false
		}
	}
	return true
}

func (m *Mesh) discovery(ctx context.Context) error {
	wake := make(chan struct{}, 1)
	changed := func() { signal(wake) }
	source := informer.Source{
		Resource:  schema.GroupVersionResource{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"},
		Namespace: m.cfg.Namespace, LabelSelector: "kubernetes.io/service-name=sqlite-operator-peers",
	}
	watch := informer.Start(ctx, m.cfg.Client, source, informer.Options{
		Handler: cache.ResourceEventHandlerFuncs{
			AddFunc:    func(any) { changed() },
			UpdateFunc: func(any, any) { changed() },
			DeleteFunc: func(any) { changed() },
		},
		Synced: changed, Recovered: changed, UnreadyOnWatchError: true,
	})
	cached, err := readMembers(m.cfg.StateDir)
	if err != nil {
		slog.Error("Reading saved peer addresses", "error", err)
	}
	m.install(ctx, cached, len(cached) > 0)
	for {
		select {
		case <-ctx.Done():
			// A reflector can finish a retry backoff during shutdown.
			select {
			case <-watch.Done():
				return nil
			case <-time.After(70 * time.Second):
				return fmt.Errorf("stopping the EndpointSlice watch took more than 70 seconds")
			}
		case <-wake:
			if !watch.Synced() {
				continue
			}
			m.listed.Store(true)
			next, err := m.snapshot(watch.View())
			if err != nil {
				informer.Report("peer EndpointSlices", err)
				continue
			}
			if !watch.Synced() {
				continue
			}
			// A list without this node can be one that is still being made.
			self := slices.ContainsFunc(next, func(v Member) bool { return v.Node == m.cfg.Node })
			first := self && !m.Known()
			if first || !slices.EqualFunc(next, m.Members(), sameMember) {
				m.install(ctx, next, self || m.Known())
				if err := saveMembers(m.cfg.StateDir, next); err != nil {
					slog.Error("Saving peer addresses", "error", err)
				}
			}
		}
	}
}

func sameMember(a, b Member) bool {
	return a.Node == b.Node && a.PodUID == b.PodUID && slices.Equal(a.Addresses, b.Addresses)
}

func (m *Mesh) lookup(node string) *link {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.links[node]
}

// install stores the members, and with them whether they come from a list.
func (m *Mesh) install(ctx context.Context, next []Member, known bool) {
	var removed []*link
	m.mu.Lock()
	links := make(map[string]*link, len(next))
	for _, v := range next {
		if v.Node == m.cfg.Node {
			continue
		}
		p := m.links[v.Node]
		if p == nil {
			p = newLink(ctx, m, v)
			m.workers.Go(p.run)
			m.workers.Go(p.reports)
		} else {
			p.update(v)
		}
		links[v.Node] = p
	}
	for node, p := range m.links {
		if links[node] == nil {
			p.remove()
			removed = append(removed, p)
		}
	}
	m.members, m.known, m.links = next, known, links
	m.mu.Unlock()
	if m.cfg.Members != nil {
		m.cfg.Members()
	}
	// Retire callbacks outside the lock. The watch is the only writer,
	// so the same node cannot rejoin ahead of its last notification.
	for _, p := range removed {
		p.notify(ctx, nil)
	}
}
