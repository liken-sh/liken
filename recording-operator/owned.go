package main

// The objects that the operator creates. For a session, they are a
// ResourceClaim, a ConfigMap for each version of the session file, the
// recorder's pod, and the archive's Jobs. For the screen of a Recorder,
// they are a Deployment, a ServiceAccount, and a RoleBinding. The tuner and the chord
// finder have a Deployment and a ServiceAccount each. The listener, the splitter, and the player
// have a Deployment and a claim each, and the last two share a claim for one
// Sink. The conductor shares that one too, and has a claim, a ServiceAccount, a
// Role, and a RoleBinding of its own. All of them are in the namespace of the Recording or the Recorder and
// have an owner reference to it, so Kubernetes deletes them with it.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The operator's watches select on labelManagedBy, so every object that
// it reads from a watch has it.
const (
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelComponent = "app.kubernetes.io/component"

	componentRecorder = "recorder"
	componentArchive  = "archive"
	componentSession  = "session"
	componentScreen   = "screen"
	componentListener = "listener"
	// componentSequencerListener is the listener of what the Sequencers play.
	componentSequencerListener = "sequencer-listener"
	componentTuner             = "tuner"
	componentChords            = "chords"
	componentSplitter          = "splitter"
	componentPlayer            = "player"

	componentConductor = "conductor"
)

// pod, job, and resourceClaim are the types of the Kubernetes API with
// the method that the stores need.
type (
	pod           struct{ corev1.Pod }
	job           struct{ batchv1.Job }
	resourceClaim struct{ resourceapi.ResourceClaim }

	deployment     struct{ appsv1.Deployment }
	serviceAccount struct{ corev1.ServiceAccount }
	roleBinding    struct{ rbacv1.RoleBinding }
	role           struct{ rbacv1.Role }

	clusterRole        struct{ rbacv1.ClusterRole }
	clusterRoleBinding struct{ rbacv1.ClusterRoleBinding }
)

func (d *deployment) GetObjectMeta() memo.Meta     { return &d.ObjectMeta }
func (a *serviceAccount) GetObjectMeta() memo.Meta { return &a.ObjectMeta }
func (b *roleBinding) GetObjectMeta() memo.Meta    { return &b.ObjectMeta }
func (r *role) GetObjectMeta() memo.Meta           { return &r.ObjectMeta }

func (p *pod) GetObjectMeta() memo.Meta           { return &p.ObjectMeta }
func (j *job) GetObjectMeta() memo.Meta           { return &j.ObjectMeta }
func (c *resourceClaim) GetObjectMeta() memo.Meta { return &c.ObjectMeta }

// maxChildName is the limit of a label's value. The Job controller copies
// the name of a Job into a label of its pods.
const maxChildName = 63

// childName returns the name of a session's object, such as
// tuesday-practice-recorder.
func childName(r *recording.Recording, suffix string) string {
	return shorten(r.Metadata.Name, maxChildName-len(suffix)-1) + "-" + suffix
}

// shorten returns a name of at most limit characters. A longer name is
// cut, and a hash of the whole name keeps two long names apart. The cut
// can come after a dot or a dash, which can't end a part of a DNS name.
func shorten(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	hash := "-" + digest([]byte(name))[:8]
	return strings.TrimRight(name[:limit-len(hash)], ".-") + hash
}

// childMeta returns the metadata of a session's object. The owner
// reference doesn't set blockOwnerDeletion. With it, a foreground deletion
// of the Recording would delete the archive Job that the deletion waits
// for.
func childMeta(r *recording.Recording, suffix, component string) metav1.ObjectMeta {
	controller := true
	return metav1.ObjectMeta{
		Name: childName(r, suffix), Namespace: r.Metadata.Namespace,
		Labels: map[string]string{labelManagedBy: componentName, labelComponent: component},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: recording.APIVersion, Kind: recording.Kind,
			Name: r.Metadata.Name, UID: types.UID(r.Metadata.UID), Controller: &controller,
		}},
	}
}

// belongs reports whether an object is one that the operator made for
// this Recording. An object with the same name can belong to somebody
// else, or to an earlier Recording of the same name, and the operator
// deletes neither.
func belongs(meta metav1.ObjectMeta, r *recording.Recording) bool {
	return ownedBy(&meta, r.Metadata.UID)
}

// ownedBy reports the same for the owner with this UID.
func ownedBy(object metav1.Object, uid string) bool {
	return slices.ContainsFunc(object.GetOwnerReferences(), func(owner metav1.OwnerReference) bool { return string(owner.UID) == uid })
}

// children reads one kind from the operator's watch of it, and writes the
// kind through the API client.
type children[T any, P informer.Object[T]] struct {
	client   *apiclient.Client
	watch    *informer.Collection
	versions *memo.Versions
	kind     string
	// collection returns the path of the kind's collection in a
	// namespace.
	collection func(namespace string) string
}

// get returns nil when the object doesn't exist. An object that the
// operator created and that the watch hasn't delivered yet comes from the
// API server, so the archive can't start beside a recorder that the
// operator has just created.
func (c children[T, P]) get(namespace, name string) (*T, error) {
	key := namespace + "/" + name
	found, err := informer.ReadSelected[T, P](c.client, informer.Held{View: c.watch.View(), Versions: c.versions}, key, c.collection(namespace)+"/"+name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	return found, err
}

// create returns false when an object with the name already exists. The
// watch selects on a label, so it can be missing an object of somebody
// else.
func (c children[T, P]) create(object P) (bool, error) {
	meta := object.GetObjectMeta()
	body, err := json.Marshal(object)
	if err != nil {
		return false, err
	}
	_, err = memo.Written[T, P](c.versions, memo.Key(meta), func() (*T, error) {
		created := new(T)
		err := createObject(c.client, c.collection(meta.GetNamespace()), c.kind+" "+meta.GetName(), body, created)
		return created, err
	})
	if errors.Is(err, apiclient.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// replace sends the whole object. The API server refuses it when somebody
// changed the object since the operator read the version in its metadata.
func (c children[T, P]) replace(object P) error {
	meta := object.GetObjectMeta()
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	_, err = memo.Written[T, P](c.versions, memo.Key(meta), func() (*T, error) {
		replaced := new(T)
		return replaced, c.client.RequestJSON(http.MethodPut, c.collection(meta.GetNamespace())+"/"+meta.GetName(), body, replaced)
	})
	return err
}

// remove deletes the object with this UID, and nothing when another
// object has its name by now. It doesn't wait until the object is gone.
func (c children[T, P]) remove(meta metav1.ObjectMeta, propagation metav1.DeletionPropagation) error {
	_, err := c.removeIf(meta, metav1.Preconditions{UID: &meta.UID}, propagation)
	return err
}

// removeUnchanged deletes the object only while it is the version that the
// operator read, and returns whether it did. What the operator saw in it
// is then true until its end.
func (c children[T, P]) removeUnchanged(meta metav1.ObjectMeta) (bool, error) {
	return c.removeIf(meta, metav1.Preconditions{UID: &meta.UID, ResourceVersion: &meta.ResourceVersion}, metav1.DeletePropagationBackground)
}

// removeNow does the same for a pod, and doesn't wait for its kubelet.
func (c children[T, P]) removeNow(meta metav1.ObjectMeta) (bool, error) {
	now, background := int64(0), metav1.DeletePropagationBackground
	return c.send(meta, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &meta.UID, ResourceVersion: &meta.ResourceVersion}, PropagationPolicy: &background, GracePeriodSeconds: &now,
	})
}

func (c children[T, P]) removeIf(meta metav1.ObjectMeta, required metav1.Preconditions, propagation metav1.DeletionPropagation) (bool, error) {
	return c.send(meta, metav1.DeleteOptions{Preconditions: &required, PropagationPolicy: &propagation})
}

// send deletes the object with these options. It returns false when the
// object is gone or no longer meets the preconditions.
func (c children[T, P]) send(meta metav1.ObjectMeta, options metav1.DeleteOptions) (bool, error) {
	options.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "DeleteOptions"}
	body, err := json.Marshal(options)
	if err != nil {
		return false, err
	}
	err = c.client.RequestJSON(http.MethodDelete, c.collection(meta.Namespace)+"/"+meta.Name, body, nil)
	if apiclient.Stale(err) {
		return false, nil
	}
	return err == nil, err
}

func podsPath(namespace string) string { return "/api/v1/namespaces/" + namespace + "/pods" }
func jobsPath(namespace string) string { return "/apis/batch/v1/namespaces/" + namespace + "/jobs" }
func claimsPath(namespace string) string {
	return "/apis/resource.k8s.io/v1/namespaces/" + namespace + "/resourceclaims"
}
func deploymentsPath(namespace string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments"
}
func serviceAccountsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/serviceaccounts"
}
func roleBindingsPath(namespace string) string {
	return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + namespace + "/rolebindings"
}
func rolesPath(namespace string) string {
	return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + namespace + "/roles"
}
func configMapsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/configmaps"
}

// hashOf returns a short name for the content of an object.
func hashOf(content any) string {
	body, _ := json.Marshal(content)
	return digest(body)[:10]
}

// ensureSession creates the ConfigMap of a session file unless it exists.
func (o *operator) ensureSession(r *recording.Recording, file sessionFile) (name string, err error) {
	object := file.configMap(r)
	body, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	err = createObject(o.client, configMapsPath(object.Namespace), "ConfigMap "+object.Name, body, nil)
	if errors.Is(err, apiclient.ErrConflict) {
		return object.Name, nil
	}
	return object.Name, err
}

func (o *operator) removeSession(namespace, name string) error {
	err := o.client.RequestJSON(http.MethodDelete, configMapsPath(namespace)+"/"+name, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}
