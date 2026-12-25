package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ncruces/go-sqlite3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/exec"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
	"github.com/liken-sh/liken/sqlite-operator/reads/pod"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

const uid = "11111111-2222-4333-8444-555555555555"

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func failsWith(t testing.TB, err error, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("the error is %v, want one with %q", err, part)
		}
	}
}

// world is a cluster with one Database, whose pods read real files.
type world struct {
	t          *testing.T
	pods       []corev1.Pod
	nodes      []string // those with a DatabaseCopy
	version    string
	dirs       map[string]string // the copy of a pod
	agent      *notifytest.Server
	mu         sync.Mutex
	started    []place
	exec       execer // replaces the pods
	namespace  string
	forbidPods string // a namespace whose pods nobody may list
	// These hide the Deployment of the operator and the DatabaseCopies.
	forbidVersion, forbidCopies bool
	stdin                       io.Reader // replaces the text for run
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, dirs: map[string]string{}, agent: notifytest.New(), version: version, namespace: "example"}
	t.Cleanup(w.agent.Stop)
	return w
}

// copy makes a copy with the tables of the operator. The Store closes at the
// end, so the log stays.
func (w *world) copy(sql string) (dir string, c *sqlite3.Conn) {
	w.t.Helper()
	dir = filepath.Join(w.t.TempDir(), uid)
	schema, err := store.ReadSchema(w.t.Context(), `CREATE TABLE plays(id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0);`)
	check(w.t, err)
	s, err := store.Open(w.t.Context(), store.Options{Dir: dir, Schema: schema, BootID: "boot-1"})
	check(w.t, err)
	w.t.Cleanup(func() { s.Close() })
	c, err = sqlite3.Open(filepath.Join(dir, "database.sqlite"))
	check(w.t, err)
	w.t.Cleanup(func() { c.Close() })
	check(w.t, c.Exec(sql))
	check(w.t, c.Exec(`UPDATE liken_state SET sealed_through = seq`)) // as the agent does after a second
	return dir, c
}

func (w *world) pod(name, namespace, node string, label map[string]string, ready bool, dir string) {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	w.dirs[name] = dir
	w.pods = append(w.pods, corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: label},
		Spec:       corev1.PodSpec{NodeName: node},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}},
	})
}

func (w *world) keeper(node string, ready bool, dir string) {
	w.nodes = append(w.nodes, node)
	w.pod("keeper-"+node, "example", node, map[string]string{keeperLabel: uid}, ready, dir)
}

func (w *world) agentOn(node string, dir string) {
	w.nodes = append(w.nodes, node)
	w.pod("agent-"+node, operatorNamespace, node, map[string]string{"app": "sqlite-operator-node"}, true, dir)
}

func (w *world) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	out.Header().Set("Content-Type", "application/json")
	reply := func(v any) { json.NewEncoder(out).Encode(v) }
	object := func(kind, name string, spec map[string]any) map[string]any {
		return map[string]any{"apiVersion": "sqlite.liken.sh/v1alpha1", "kind": kind, "spec": spec, "metadata": map[string]any{
			"name": name, "namespace": "example", "uid": uid,
			"ownerReferences": []any{map[string]any{"apiVersion": "sqlite.liken.sh/v1alpha1", "kind": "Database", "name": "progress", "uid": uid, "controller": true}},
		}}
	}
	list := func(kind string, items []any) {
		reply(map[string]any{"apiVersion": "sqlite.liken.sh/v1alpha1", "kind": kind, "metadata": map[string]any{}, "items": items})
	}
	refuse := func(code int, reason metav1.StatusReason, message string) {
		out.WriteHeader(code)
		reply(metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: "Failure", Reason: reason, Message: message, Code: int32(code)})
	}
	const group = "/apis/sqlite.liken.sh/v1alpha1/namespaces/example/"
	namespace, pods := strings.CutPrefix(r.URL.Path, "/api/v1/namespaces/")
	switch {
	case r.URL.Path == "/apis/apps/v1/deployments" && w.forbidVersion:
		refuse(http.StatusForbidden, metav1.StatusReasonForbidden, `deployments.apps is forbidden: User "ada" cannot list resource "deployments"`)
	case r.URL.Path == "/apis/apps/v1/deployments":
		d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "sqlite-operator", Labels: map[string]string{pluginLabel: pluginDomain}}}
		d.Spec.Template.Spec.Containers = []corev1.Container{{Image: "ghcr.io/liken-sh/sqlite-operator:" + w.version}}
		reply(appsv1.DeploymentList{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DeploymentList"}, Items: []appsv1.Deployment{d}})
	case r.URL.Path == group+"databases/progress":
		reply(object("Database", "progress", nil))
	case r.URL.Path == group+"databases":
		list("DatabaseList", []any{object("Database", "progress", nil), object("Database", "settings", nil)})
	case r.URL.Path == group+"databasecopies" && w.forbidCopies:
		refuse(http.StatusForbidden, metav1.StatusReasonForbidden, `databasecopies.sqlite.liken.sh is forbidden: User "ada" cannot list resource "databasecopies"`)
	case r.URL.Path == group+"databasecopies":
		var items []any
		for _, node := range w.nodes {
			items = append(items, object("DatabaseCopy", "progress-"+node, map[string]any{"node": node}))
		}
		list("DatabaseCopyList", items)
	case pods && strings.HasSuffix(namespace, "/pods"):
		namespace = strings.TrimSuffix(namespace, "/pods")
		if namespace == w.forbidPods {
			refuse(http.StatusForbidden, metav1.StatusReasonForbidden, `pods is forbidden: User "ada" cannot list resource "pods"`)
			return
		}
		wanted, err := labels.Parse(r.URL.Query().Get("labelSelector"))
		if err != nil {
			refuse(http.StatusBadRequest, metav1.StatusReasonBadRequest, err.Error())
			return
		}
		node := strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "spec.nodeName=")
		found := slices.DeleteFunc(slices.Clone(w.pods), func(p corev1.Pod) bool {
			return p.Namespace != namespace || !wanted.Matches(labels.Set(p.Labels)) || node != "" && p.Spec.NodeName != node
		})
		reply(corev1.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, Items: found})
	default:
		refuse(http.StatusNotFound, metav1.StatusReasonNotFound, r.URL.Path+" not found")
	}
}

// inPod is a pods/exec that runs the subcommand in this process.
func (w *world) inPod(ctx context.Context, at place, stdin io.Reader, stdout, stderr io.Writer) error {
	w.mu.Lock()
	w.started = append(w.started, at)
	w.mu.Unlock()
	if w.exec != nil {
		return w.exec(ctx, at, stdin, stdout, stderr)
	}
	dir := w.dirs[at.Pod]
	places := pod.Places{Keeper: dir, Copies: filepath.Dir(dir), Agent: func(string) *notify.Client { return w.agent.Client() }}
	if err := places.Serve(ctx, stdin, stdout); err != nil {
		io.WriteString(stderr, "sqlite-operator: "+err.Error()+"\n")
		return exec.CodeExitError{Err: errors.New("command terminated with exit code 1"), Code: 1}
	}
	return nil
}

// run is the plugin with these arguments.
func (w *world) run(stdin string, args ...string) (stdout, stderr string, err error) {
	w.t.Helper()
	server := apiservertest.Start(w.t, w)
	var out, said bytes.Buffer
	in := w.stdin
	if in == nil {
		in = strings.NewReader(stdin)
	}
	p := plugin{stdin: in, stdout: &out, stderr: &said, connect: func(genericclioptions.RESTClientGetter) (*cluster, error) {
		clientset, err := kubernetes.NewForConfig(server.Config())
		if err != nil {
			return nil, err
		}
		dyn, err := dynamic.NewForConfig(server.Config())
		return &cluster{clientset: clientset, dynamic: dyn, namespace: w.namespace, exec: w.inPod}, err
	}}
	err = p.run(w.t.Context(), args)
	return out.String(), said.String(), err
}

// readFrom is where the plugin started a read.
func (w *world) readFrom() (pods []string) {
	for _, at := range w.started {
		pods = append(pods, at.Pod+"/"+at.Container+"/"+at.UID)
	}
	w.started = nil
	return pods
}

func TestThePodOfARead(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	w.keeper("node-1", false, dir)
	w.keeper("node-2", true, dir)
	w.keeper("node-3", true, dir)
	w.agentOn("node-2", dir)
	w.agentOn("node-4", dir)
	for _, tc := range []struct {
		name string
		args []string
		pod  string
	}{
		{"any keeper that is ready", nil, "keeper-node-2/keeper/"},
		{"the keeper of a node", []string{"--node", "node-3"}, "keeper-node-3/keeper/"},
		{"a keeper that is not ready", []string{"--node", "node-1"}, "keeper-node-1/keeper/"},
		{"the agent of a node without a keeper", []string{"--node", "node-4"}, "agent-node-4/agent/" + uid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, said, err := w.run("", append([]string{"query", "progress", "SELECT position FROM plays"}, tc.args...)...)
			check(t, err)
			if out != "POSITION\n7\n" || said != "" {
				t.Errorf("the output is %q, and %q", out, said)
			}
			if got := w.readFrom(); !slices.Equal(got, []string{tc.pod}) {
				t.Errorf("read %v, want %s", got, tc.pod)
			}
		})
	}
	t.Run("a node without a pod", func(t *testing.T) {
		_, _, err := w.run("", "query", "progress", "SELECT 1", "--node", "node-9")
		failsWith(t, err, `no keeper and no agent runs on the node "node-9"`)
	})
}

func TestNoReadyKeeper(t *testing.T) {
	w := newWorld(t)
	w.keeper("node-1", false, "")
	for _, verb := range [][]string{{"query", "progress", "SELECT 1"}, {"backup", "progress"}, {"lost", "progress"}} {
		t.Run(verb[0], func(t *testing.T) {
			_, _, err := w.run("", verb...)
			failsWith(t, err, "no keeper of the Database is ready", "kubectl -n example get pods -l sqlite.liken.sh/database-uid="+uid, "--node")
		})
	}
}

func TestARefusal(t *testing.T) {
	w := newWorld(t)
	w.agentOn("node-1", "")
	w.forbidPods = operatorNamespace
	_, _, err := w.run("", "query", "progress", "SELECT 1", "--node", "node-1")
	failsWith(t, err, "listing the agents", `User "ada" cannot list resource "pods"`)

	_, _, err = w.run("", "query", "films", "SELECT 1")
	failsWith(t, err, `reading the Database "films" of the namespace example`, "not found")
}

func TestTheVersions(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	w.version = "2026.12.24-001"
	_, said, err := w.run("", "query", "progress", "SELECT 1")
	check(t, err)
	if !strings.Contains(said, "the operator is 2026.12.24-001") {
		t.Errorf("the plugin said %q", said)
	}
	_, said, err = w.run("", "query", "progress", "SELECT 1", "--force")
	check(t, err)
	if said != "" {
		t.Errorf("with --force the plugin said %q", said)
	}
}
