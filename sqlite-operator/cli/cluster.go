package main

// This file reads what the plugin needs from the API server: the version of
// the operator, the Database, the nodes that have a copy, and the pod in which
// the copy of a node can be read.

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	// The namespace of the operator and its agents.
	operatorNamespace = "liken-system"

	// The label that the `liken` CLI selects on to find an operator's
	// workload, and this operator's value for it.
	pluginLabel  = "cli.liken.sh/plugin"
	pluginDomain = "sqlite"

	// The operator puts the UID of the Database on each keeper.
	keeperLabel = "sqlite.liken.sh/database-uid"
	agentLabel  = "app=sqlite-operator-node"

	keeperContainer = "keeper"
	agentContainer  = "agent"
)

var (
	pluginSelector = pluginLabel + "=" + pluginDomain

	databases = schema.GroupVersionResource{Group: "sqlite.liken.sh", Version: "v1alpha1", Resource: "databases"}
	copies    = schema.GroupVersionResource{Group: "sqlite.liken.sh", Version: "v1alpha1", Resource: "databasecopies"}
)

// cluster is the clients, and the namespace of the kube flags.
type cluster struct {
	clientset kubernetes.Interface
	dynamic   dynamic.Interface
	namespace string
	exec      execer
	stderr    io.Writer
}

func connect(getter genericclioptions.RESTClientGetter) (*cluster, error) {
	config, err := getter.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	namespace, _, err := getter.ToRawKubeConfigLoader().Namespace()
	if err != nil {
		return nil, err
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	return &cluster{clientset: clientset, dynamic: dyn, namespace: namespace, exec: execThrough(config, clientset)}, nil
}

// checkVersion warns when the plugin and the operator are from two releases.
// A person who can read only one namespace cannot learn the version, and the
// verbs work without it.
func (c *cluster) checkVersion(ctx context.Context, force bool) {
	operator, err := operatorVersion(ctx, c.clientset)
	if err != nil {
		fmt.Fprintf(c.stderr, "reading the operator version: %v\n", err)
	}
	if action, message := decideVersionAction(version, operator, ""); action != actionRun && !force {
		fmt.Fprintln(c.stderr, message)
	}
}

// operatorVersion returns the image tag of the first container of the
// Deployment with the plugin label.
func operatorVersion(ctx context.Context, clientset kubernetes.Interface) (string, error) {
	deployments, err := clientset.AppsV1().Deployments("").List(ctx, metav1.ListOptions{LabelSelector: pluginSelector})
	if err != nil {
		return "", err
	}
	if len(deployments.Items) == 0 {
		return "", fmt.Errorf("no Deployment has the label %s", pluginSelector)
	}
	containers := deployments.Items[0].Spec.Template.Spec.Containers
	if len(containers) == 0 {
		return "", fmt.Errorf("the operator Deployment has no container")
	}
	return imageTag(containers[0].Image), nil
}

// imageTag returns the tag of an image reference, or an empty string
// for a reference with no tag or with a digest.
func imageTag(image string) string {
	if at := strings.LastIndex(image, "@"); at >= 0 {
		image = image[:at]
	}
	colon := strings.LastIndex(image, ":")
	if colon < 0 || strings.Contains(image[colon+1:], "/") {
		return ""
	}
	return image[colon+1:]
}

// place is where the copy of one node can be read.
type place struct {
	Node, Namespace, Pod, Container string
	// UID is the Database, and only the agent needs it.
	UID string
}

// uidOf reads the Database.
func (c *cluster) uidOf(ctx context.Context, database string) (string, error) {
	d, err := c.dynamic.Resource(databases).Namespace(c.namespace).Get(ctx, database, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("reading the Database %q of the namespace %s: %w", database, c.namespace, err)
	}
	return string(d.GetUID()), nil
}

// keepers lists the keepers that are on a node, in the order of their names.
func (c *cluster) keepers(ctx context.Context, uid string) ([]corev1.Pod, error) {
	list, err := c.clientset.CoreV1().Pods(c.namespace).List(ctx, metav1.ListOptions{LabelSelector: keeperLabel + "=" + uid})
	if err != nil {
		return nil, fmt.Errorf("listing the keepers: %w", err)
	}
	pods := slices.DeleteFunc(list.Items, func(p corev1.Pod) bool { return p.Spec.NodeName == "" || p.DeletionTimestamp != nil })
	slices.SortFunc(pods, func(a, b corev1.Pod) int { return strings.Compare(a.Name, b.Name) })
	return pods, nil
}

func inKeeper(p corev1.Pod) place {
	return place{Node: p.Spec.NodeName, Namespace: p.Namespace, Pod: p.Name, Container: keeperContainer}
}

// placeOf chooses the pod: any keeper that is ready, or the one that can read
// the copy of the node. The agent runs as root in the namespace of the
// operator, so only a person who names a node without a keeper gets there.
func (c *cluster) placeOf(ctx context.Context, uid, node string) (place, error) {
	keepers, err := c.keepers(ctx, uid)
	if err != nil {
		return place{}, err
	}
	for _, p := range keepers {
		if node == "" && podReady(p) || node == p.Spec.NodeName && p.Status.Phase == corev1.PodRunning {
			return inKeeper(p), nil
		}
	}
	if node == "" {
		return place{}, noKeeper(c.namespace, uid)
	}
	agents, err := c.clientset.CoreV1().Pods(operatorNamespace).List(ctx, metav1.ListOptions{
		LabelSelector: agentLabel, FieldSelector: "spec.nodeName=" + node,
	})
	if err != nil {
		return place{}, fmt.Errorf("the node %s has no keeper that runs, and listing the agents: %w", node, err)
	}
	for _, p := range agents.Items {
		if p.Spec.NodeName == node && p.Status.Phase == corev1.PodRunning && p.DeletionTimestamp == nil {
			return place{Node: node, Namespace: p.Namespace, Pod: p.Name, Container: agentContainer, UID: uid}, nil
		}
	}
	return place{}, fmt.Errorf("no keeper and no agent runs on the node %q", node)
}

func noKeeper(namespace, uid string) error {
	return fmt.Errorf("no keeper of the Database is ready. Look at them with kubectl -n %s get pods -l %s=%s, or name a node that has a copy with --node",
		namespace, keeperLabel, uid)
}

func podReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// nodesWithCopies lists the nodes that have a DatabaseCopy of the Database. An
// empty uid gives those of every Database in the namespace.
func nodesWithCopies(ctx context.Context, client dynamic.Interface, namespace, uid string) ([]string, error) {
	list, err := client.Resource(copies).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing the DatabaseCopies: %w", err)
	}
	var nodes []string
	for _, item := range list.Items {
		owner := metav1.GetControllerOf(&item)
		if uid != "" && (owner == nil || string(owner.UID) != uid) {
			continue
		}
		if node, _, _ := unstructured.NestedString(item.Object, "spec", "node"); node != "" {
			nodes = append(nodes, node)
		}
	}
	slices.Sort(nodes)
	return slices.Compact(nodes), nil
}

func listDatabases(ctx context.Context, client dynamic.Interface, namespace string) ([]string, error) {
	list, err := client.Resource(databases).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.GetName())
	}
	return names, nil
}
