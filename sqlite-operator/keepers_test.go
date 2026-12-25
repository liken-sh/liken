package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

func TestOwnedKeepers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		a := startControl(t, d, node("a", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		equal(t, meta.IsControlledBy(&dep, &d), true)
		budget := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets")
		equal(t, meta.IsControlledBy(&budget, &d), true)
		equal(t, len(a.all("databasecopies")), 0) // The agents make them.
		s := dep.Spec.Template.Spec
		equal(t, s.Volumes[0].CSI.Driver, "sqlite.liken.sh")
		equal(t, s.Volumes[0].CSI.VolumeAttributes["database"], d.Name)
		equal(t, *s.AutomountServiceAccountToken, false)
		c := s.Containers[0]
		equal(t, *c.SecurityContext.RunAsNonRoot, true)
		equal(t, *c.SecurityContext.AllowPrivilegeEscalation, false)
		equal(t, *c.SecurityContext.ReadOnlyRootFilesystem, true)
		equal(t, c.SecurityContext.Capabilities.Drop[0], core.Capability("ALL"))
		equal(t, c.ReadinessProbe.HTTPGet.Port.IntVal, c.Ports[0].ContainerPort)
		equal(t, *s.Tolerations[0].TolerationSeconds, int64(1800))
		equal(t, *s.Tolerations[1].TolerationSeconds, int64(1800))
		equal(t, s.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0].TopologyKey, core.LabelHostname)
		equal(t, dep.Spec.Strategy.RollingUpdate.MaxSurge.IntValue(), 0)
		equal(t, dep.Spec.Strategy.RollingUpdate.MaxUnavailable.IntValue(), 1)
	})
}

func TestDamagedAndDeletedChildrenAreRepaired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		dep.Spec.Template.Spec.Containers[0].Image = "wrong"
		dep.Spec.Replicas = new(int32(5))
		a.change("deployments", dep)
		fixed := only[apps.Deployment](t, a, "deployments")
		equal(t, *fixed.Spec.Replicas, int32(1))
		equal(t, fixed.Spec.Template.Spec.Containers[0].Image, "example:v1")
		budget := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets")
		budget.Spec.MaxUnavailable = nil
		a.change("poddisruptionbudgets", budget)
		equal(t, only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets").Spec.MaxUnavailable.IntValue(), 1)
		a.remove("poddisruptionbudgets", budget.Name)
		equal(t, only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets").Name, budget.Name)
		a.remove("deployments", dep.Name)
		equal(t, only[apps.Deployment](t, a, "deployments").Name, dep.Name)
		equal(t, slices.Contains(a.reasons(), "KeeperDeploymentRepaired"), true)
	})
}

func replacement(t *testing.T, a *controlAPI, old apps.Deployment) apps.Deployment {
	t.Helper()
	deps := a.all("deployments")
	equal(t, len(deps), 2)
	i := slices.IndexFunc(deps, func(i *unstructured.Unstructured) bool { return i.GetName() != old.Name })
	next, err := informer.Convert[apps.Deployment](deps[i])
	check(t, err)
	return next
}

func TestSelectorChangeWaitsForNewKeepersAndAgentRollout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"pool": "x"}}
		a := startControl(t, d, node("a", "x"), node("b", "x"), node("c", "y"), node("d", "y"))
		old := only[apps.Deployment](t, a, "deployments")
		a.ready(old, "a", "b")
		d = only[sqlite.Database](t, a, "databases")
		d.Spec.Durable.NodeSelector.MatchLabels["pool"] = "y"
		d.Generation++
		a.change("databases", d)
		next := replacement(t, a, old)
		equal(t, next.Spec.Template.Spec.NodeSelector["pool"], "y")
		a.ready(next, "c")
		equal(t, len(a.all("deployments")), 2)
		ds := availableAgents()
		ds.Status.NumberAvailable = 1
		a.change("daemonsets", ds)
		a.ready(next, "c", "d")
		equal(t, len(a.all("deployments")), 2)
		a.change("daemonsets", availableAgents())
		equal(t, only[apps.Deployment](t, a, "deployments").Name, next.Name)
	})
}

func TestShortPlacementDoesNotRetireTheOldKeepers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"pool": "x"}}
		a := startControl(t, d, node("a", "x"), node("b", "x"), node("c", "y"))
		old := only[apps.Deployment](t, a, "deployments")
		a.ready(old, "a", "b")
		d = only[sqlite.Database](t, a, "databases")
		d.Generation++
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{{Key: "pool", Operator: meta.LabelSelectorOpIn, Values: []string{"y"}}}}
		a.change("databases", d)
		next := replacement(t, a, old)
		equal(t, *next.Spec.Replicas, int32(1))
		expression := next.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0]
		equal(t, expression.Operator, core.NodeSelectorOpIn)
		a.ready(next, "c")
		equal(t, len(a.all("deployments")), 2)
		a.change("nodes", node("d", "y"))
		next = replacement(t, a, old)
		equal(t, *next.Spec.Replicas, int32(2))
		a.ready(next, "c", "d")
		equal(t, only[apps.Deployment](t, a, "deployments").Name, next.Name)
	})
}

// TestTheNewKeepersCanUseTheNodesOfTheOldOnes has two selectors for the same
// nodes. The new keepers have no other place.
func TestTheNewKeepersCanUseTheNodesOfTheOldOnes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes []string
	}{
		{"with a node for each copy", []string{"a", "b"}},
		{"with fewer nodes than copies", []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := startControl(t, example())
				for _, name := range tc.nodes {
					a.change("nodes", node(name, "x"))
				}
				old := only[apps.Deployment](t, a, "deployments")
				a.ready(old, tc.nodes...)
				d := only[sqlite.Database](t, a, "databases")
				d.Generation++
				d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"pool": "x"}}
				a.change("databases", d)
				next := replacement(t, a, old)
				apart, err := meta.LabelSelectorAsSelector(next.Spec.Template.Spec.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0].LabelSelector)
				check(t, err)
				equal(t, apart.Matches(labels.Set(old.Spec.Template.Labels)), false)
				equal(t, apart.Matches(labels.Set(next.Spec.Template.Labels)), true)
				a.ready(next, tc.nodes...)
				equal(t, only[apps.Deployment](t, a, "deployments").Name, next.Name)
				got := only[sqlite.Database](t, a, "databases")
				equal(t, condition(t, got, "Ready").Reason != "MovingKeepers", true)
			})
		})
	}
}

// allow is what the disruption controller writes.
func (a *controlAPI) allow(t *testing.T, disruptions int32) {
	b := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets")
	b.Status.DisruptionsAllowed, b.Status.ObservedGeneration = disruptions, b.Generation
	a.change("poddisruptionbudgets", b)
}

func (a *controlAPI) keeperNodes(t *testing.T) string {
	var nodes []string
	for _, u := range a.all("pods") {
		p, err := informer.Convert[core.Pod](u)
		check(t, err)
		if p.Labels[keeperLabel] != "" {
			nodes = append(nodes, p.Spec.NodeName)
		}
	}
	slices.Sort(nodes)
	return strings.Join(nodes, " ")
}

func TestAKeeperLeavesANodeThatLostItsLabel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"pool": "x"}}
		a := startControl(t, d, node("a", "x"), node("b", "x"), node("c", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		a.ready(dep, "a", "b")
		equal(t, only[sqlite.Database](t, a, "databases").Status.ReadyKeepers, 2)
		a.allow(t, 0)
		a.change("nodes", node("b", "y"))
		got := only[sqlite.Database](t, a, "databases")
		equal(t, got.Status.ReadyKeepers, 1) // Its copy is not durable now.
		equal(t, condition(t, got, "Ready").Reason, "MovingKeepers")
		equal(t, a.keeperNodes(t), "a b") // The budget allows nothing yet.
		a.allow(t, 1)
		equal(t, a.keeperNodes(t), "a")
		equal(t, slices.Contains(a.reasons(), "KeeperEvicted"), true)
		a.allow(t, 0)
		a.ready(dep, "a", "c")
		equal(t, condition(t, only[sqlite.Database](t, a, "databases"), "Ready").Reason, "KeepersReady")
	})
}

// TestAMisplacedKeeperGoesBeforeTheScaleDown keeps the Deployment from
// choosing the keeper that is in its right place.
func TestAMisplacedKeeperGoesBeforeTheScaleDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"pool": "x"}}
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		a.ready(only[apps.Deployment](t, a, "deployments"), "a", "b")
		a.change("nodes", node("b", "y"))
		equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(2))
		a.allow(t, 1)
		equal(t, a.keeperNodes(t), "a")
		equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(1))
	})
}

func TestTaintsAndTolerations(t *testing.T) {
	tainted := func(key string, effect core.TaintEffect) core.Node {
		n := node("b", "x")
		n.Spec.Taints = []core.Taint{{Key: key, Value: "true", Effect: effect}}
		return n
	}
	tolerates := []core.Toleration{{Key: "example.com/storage", Operator: core.TolerationOpEqual, Value: "true"}}
	for _, tc := range []struct {
		name        string
		node        core.Node
		tolerations []core.Toleration
		want        int32
	}{
		{"a taint keeps the keeper away", tainted("example.com/storage", core.TaintEffectNoSchedule), nil, 1},
		{"a toleration lets it in", tainted("example.com/storage", core.TaintEffectNoSchedule), tolerates, 2},
		{"another taint does not match", tainted("example.com/other", core.TaintEffectNoExecute), tolerates, 1},
		{"a preference is no obstacle", tainted("example.com/other", core.TaintEffectPreferNoSchedule), nil, 2},
		{"a cordon does not count", tainted(core.TaintNodeUnschedulable, core.TaintEffectNoSchedule), nil, 2},
		{"a node that is away comes back", tainted(core.TaintNodeUnreachable, core.TaintEffectNoExecute), nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := example()
			d.Spec.Durable.Tolerations = tc.tolerations
			p, err := placement(&d, []core.Node{node("a", "x"), tc.node}, nil, nil)
			check(t, err)
			equal(t, p.count, tc.want)
		})
	}
}

// TestATaintForARepairLeavesTheKeeper has a taint that only new pods see. The
// keeper there runs on, so it still counts.
func TestATaintForARepairLeavesTheKeeper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.Tolerations = []core.Toleration{{Key: "example.com/storage", Operator: core.TolerationOpExists}}
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		equal(t, dep.Spec.Template.Spec.Tolerations[2], d.Spec.Durable.Tolerations[0])
		a.ready(dep, "a", "b")
		n := node("b", "x")
		n.Spec.Taints = []core.Taint{{Key: "example.com/repair", Effect: core.TaintEffectNoSchedule}}
		a.change("nodes", n)
		equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(2))
		a.ready(dep, "a")
		equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(1))
		equal(t, condition(t, only[sqlite.Database](t, a, "databases"), "InsufficientNodes").Status, conditions.True)
	})
}

func TestOneCopyIsSafeToEvictWhenItIsHeldElsewhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Durable.Copies = 1
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		a.ready(only[apps.Deployment](t, a, "deployments"), "a")
		safe := func() string { return condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe").Reason }
		equal(t, safe(), "NoSpareKeeper")
		report := func(node string, evict conditions.Status) {
			a.change("databasecopies", aCopy(d, node, sqlite.DatabaseCopyStatus{Conditions: []sqlite.Condition{
				{Type: sqlite.SafeToRemove, Status: conditions.False, Reason: sqlite.Mounted},
				{Type: sqlite.SafeToEvict, Status: evict}}}))
		}
		report("b", conditions.True) // It is about another copy.
		equal(t, safe(), "NoSpareKeeper")
		report("a", conditions.True) // The keeper mounts it.
		equal(t, safe(), "HeldElsewhere")
		report("a", conditions.False)
		equal(t, safe(), "NoSpareKeeper")
	})
}

func TestRepairPreservesFinalizers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		dep.Finalizers = []string{"example.com/protect"}
		dep.Spec.Paused = true
		a.change("deployments", dep)
		after := only[apps.Deployment](t, a, "deployments")
		equal(t, after.Spec.Paused, false)
		equal(t, slices.Equal(after.Finalizers, dep.Finalizers), true)
	})
}

func TestAgentRestartDelaysKeeperRolloutDuringDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"), node("b", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		a.ready(dep, "a", "b")
		ds := availableAgents()
		ds.Generation++
		a.change("daemonsets", ds)
		equal(t, condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe").Reason, "AgentsUnavailable")
		n := node("a", "x")
		n.Spec.Unschedulable = true
		a.change("nodes", n)
		dep.Spec.Template.Spec.Containers[0].Image = "example:previous"
		a.ready(dep, "b")
		pending := only[apps.Deployment](t, a, "deployments")
		equal(t, *pending.Spec.Replicas, int32(2))
		equal(t, pending.Spec.Template.Spec.Containers[0].Image, "example:previous")
		ds.Status.ObservedGeneration = ds.Generation
		a.change("daemonsets", ds)
		equal(t, only[apps.Deployment](t, a, "deployments").Spec.Template.Spec.Containers[0].Image, "example:v1")
	})
}

func TestDatabaseDeletionCannotRecreateCollectedChildren(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		budget := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets")
		a.remove("databases", "example")
		// Model garbage collection after the owner deletion reaches its watch.
		a.remove("deployments", dep.Name)
		a.remove("poddisruptionbudgets", budget.Name)
		equal(t, len(a.all("deployments")), 0)
		equal(t, len(a.all("poddisruptionbudgets")), 0)
		replacement := example()
		replacement.UID = "next"
		a.change("databases", replacement)
		equal(t, only[apps.Deployment](t, a, "deployments").Name != dep.Name, true)
	})
}
