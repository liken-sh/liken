package main

// The pods that the matcher runs: the program of each Sequencer, and the
// sender of each MidiClock with spec.internal. Each has one ResourceClaim
// and one plain Pod, both with one fixed name.
//
// It isn't a Deployment, because the claim ties the pod to one machine. A
// Deployment replaces a pod that the machine rejects at once, again and
// again. This file waits longer after each one, as kubernetes/endedpods
// says.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const (
	// The matcher watches only the pods and the claims with this label.
	managedByLabel = "app.kubernetes.io/managed-by"

	// specAnnotation has a hash of what the object was made from. It
	// leaves out what a release of the operator can change, so an upgrade
	// replaces no pod that plays.
	specAnnotation = domain + "/spec"
	// wishAnnotation is on a claim, with a hash of the fields of the spec
	// that it came from. It says whether the claim is still the right one
	// while its clock or its synthesizer can't be found.
	wishAnnotation = domain + "/wish"
	// heardAnnotation is on the claim of a Sequencer with spec.hears, with the
	// ports that the version in specAnnotation has. One patch writes both. The
	// status can't say it, because its write can fail after the patch.
	heardAnnotation = domain + "/heard"
	// triesAnnotation counts the pods before this one that the kubelet
	// ended, for kubernetes/endedpods.
	triesAnnotation = domain + "/tries"
	// readerAnnotation has the image that the matcher asked for in the
	// container patterns. An admission webhook can write another name into
	// the pod, such as one of a registry mirror.
	readerAnnotation = domain + "/patterns-image"

	// programPriority is the PriorityClass of deploy/priorityclass.yaml,
	// and programClass the DeviceClass of deploy/deviceclass.yaml.
	programPriority = "midi-program"
	programClass    = "midi-program"

	// programContainer is the container that sends the MIDI.
	programContainer = "program"
)

// pod and resourceClaimObject are the types of the Kubernetes API with the
// method that the stores need.
type (
	pod                 struct{ corev1.Pod }
	resourceClaimObject struct{ resourceapi.ResourceClaim }
)

func (p *pod) GetObjectMeta() memo.Meta                 { return &p.ObjectMeta }
func (c *resourceClaimObject) GetObjectMeta() memo.Meta { return &c.ObjectMeta }

func podsPath(namespace string) string { return "/api/v1/namespaces/" + namespace + "/pods" }
func resourceClaimsPath(namespace string) string {
	return "/apis/resource.k8s.io/v1/namespaces/" + namespace + "/resourceclaims"
}

// children reads one kind from the matcher's watch of it, and writes it
// through the API client.
type children[T any, P informer.Object[T]] struct {
	client     *apiclient.Client
	watch      *informer.Collection
	versions   *memo.Versions
	collection func(namespace string) string
}

// get returns nil when no object with the label has the name.
func (c children[T, P]) get(namespace, name string) (*T, error) {
	found, err := informer.ReadSelected[T, P](c.client, informer.Held{View: c.watch.View(), Versions: c.versions}, namespace+"/"+name, c.collection(namespace)+"/"+name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	return found, err
}

func (c children[T, P]) create(object P) error {
	meta := object.GetObjectMeta()
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	_, err = memo.Written[T, P](c.versions, memo.Key(meta), func() (*T, error) {
		created := new(T)
		return created, c.client.RequestJSON(http.MethodPost, c.collection(meta.GetNamespace()), body, created)
	})
	return err
}

// remove deletes the object with this UID, and never another one that has
// its name by now.
func (c children[T, P]) remove(meta metav1.ObjectMeta) error {
	body, err := json.Marshal(metav1.DeleteOptions{
		TypeMeta:      metav1.TypeMeta{APIVersion: "v1", Kind: "DeleteOptions"},
		Preconditions: &metav1.Preconditions{UID: &meta.UID},
	})
	if err != nil {
		return err
	}
	err = c.versions.Send(meta.Namespace+"/"+meta.Name, func() (string, error) {
		return "", c.client.RequestJSON(http.MethodDelete, c.collection(meta.Namespace)+"/"+meta.Name, body, nil)
	})
	if errors.Is(err, apiclient.ErrNotFound) || errors.Is(err, apiclient.ErrConflict) {
		return nil
	}
	return err
}

// annotate changes annotations of the object with this UID, and of no other
// one that has its name by now.
func (c children[T, P]) annotate(meta metav1.ObjectMeta, annotations map[string]string) error {
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"uid": meta.UID, "annotations": annotations}})
	if err != nil {
		return err
	}
	_, err = memo.Written[T, P](c.versions, memo.Key(&meta), func() (*T, error) {
		changed := new(T)
		return changed, c.client.Request(http.MethodPatch, c.collection(meta.Namespace)+"/"+meta.Name, "application/merge-patch+json", body, changed)
	})
	return err
}

// workload is what one owner needs: a claim, and the pod that has it.
type workload struct {
	owner           metav1.OwnerReference
	namespace, name string
	// wish is what the spec says of the claim. The versions say what the
	// claim and the pod are for. When one changes, the object is replaced.
	// They come from names and not from the objects that we make of them, so
	// that an upgrade of the operator replaces no program.
	wish, claimVersion, podVersion string
	// lastClaimVersion is for the ports that the program heard until now. A claim
	// that has it still fits, and gets claimVersion.
	lastClaimVersion string
	claim            resourceapi.ResourceClaimSpec
	annotations      map[string]string
	pod              corev1.PodSpec
}

// fits reports whether a claim is still the right one.
func (w workload) fits(claim *resourceClaimObject) bool {
	version := claim.Annotations[specAnnotation]
	return version == w.claimVersion || w.lastClaimVersion != "" && version == w.lastClaimVersion
}

func digestOf(content any) string {
	body, _ := json.Marshal(content)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:8])
}

func (w workload) claimObject() *resourceClaimObject {
	object := &resourceClaimObject{resourceapi.ResourceClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "resource.k8s.io/v1", Kind: "ResourceClaim"},
		ObjectMeta: w.meta(w.claimVersion), Spec: w.claim,
	}}
	object.Annotations[wishAnnotation] = w.wish
	for key, value := range w.annotations {
		object.Annotations[key] = value
	}
	return object
}

func (w workload) podObject(tries int) *pod {
	object := &pod{corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: w.meta(w.podVersion), Spec: w.pod,
	}}
	if reader := readerOf(w.pod); reader != "" {
		object.Annotations[readerAnnotation] = reader
	}
	if tries > 0 {
		endedpods.SetTries(object.Annotations, triesAnnotation, tries)
	}
	return object
}

func (w workload) meta(version string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name: w.name, Namespace: w.namespace, OwnerReferences: []metav1.OwnerReference{w.owner},
		Labels:      map[string]string{managedByLabel: component},
		Annotations: map[string]string{specAnnotation: version},
	}
}

func ownerOf(kind string, of metadata) metav1.OwnerReference {
	return metav1.OwnerReference{APIVersion: apiVersion, Kind: kind, Name: of.Name, UID: types.UID(of.UID), Controller: new(true)}
}

// controls reports whether the object is one that the matcher made for
// this owner. An object of an earlier owner with the same name isn't.
func controls(uid types.UID, meta metav1.ObjectMeta) bool {
	return slices.ContainsFunc(meta.OwnerReferences, func(owner metav1.OwnerReference) bool {
		return owner.Controller != nil && *owner.Controller && owner.UID == uid
	})
}

// ensure brings the claim and the pod nearer to what the workload says.
// It returns the pod, or why there is none yet. Each step that waits for
// the cluster ends in an event of a watch, which starts the next pass.
func (m *matcher) ensure(w workload) (*pod, *problem, error) {
	claim, err := m.claims.get(w.namespace, w.name)
	if err != nil {
		return nil, nil, err
	}
	running, err := m.pods.get(w.namespace, w.name)
	if err != nil {
		return nil, nil, err
	}
	if claim != nil && !controls(w.owner.UID, claim.ObjectMeta) {
		return nil, m.taken("ResourceClaim", w), nil
	}
	if running != nil && !controls(w.owner.UID, running.ObjectMeta) {
		return nil, m.taken("Pod", w), nil
	}
	switch {
	case claim != nil && !w.fits(claim):
		// The kubelet releases the claim after the pod ended, so both go.
		return nil, endingPod(w), m.removeBoth(claim, running)
	case claim != nil && claim.DeletionTimestamp != nil:
		return nil, endingPod(w), m.removeBoth(nil, running)
	case claim == nil && running != nil:
		return nil, endingPod(w), m.removeBoth(nil, running)
	case claim == nil:
		err := m.claims.create(w.claimObject())
		if errors.Is(err, apiclient.ErrConflict) {
			return nil, m.taken("ResourceClaim", w), nil
		}
		if err != nil {
			return nil, m.refused("ResourceClaim", w, err), nil
		}
	}

	if claim != nil && claim.Annotations[specAnnotation] != w.claimVersion {
		// This comes before the status. A claim of the release 2027.01.01-001 has
		// no heardAnnotation until this patch, and then the next pass takes the
		// last ports from the status.
		if err := m.claims.annotate(claim.ObjectMeta, w.claimObject().Annotations); err != nil {
			return nil, nil, fmt.Errorf("writing the version of the ResourceClaim %s/%s: %w", w.namespace, w.name, err)
		}
	}

	tries := 0
	if running != nil {
		if running.DeletionTimestamp != nil {
			return nil, endingPod(w), nil
		}
		if running.Annotations[specAnnotation] != w.podVersion {
			return nil, endingPod(w), m.pods.remove(running.ObjectMeta)
		}
		if readsWithAnotherImage(running, w.pod) {
			return nil, endingPod(w), m.pods.remove(running.ObjectMeta)
		}
		if !endedpods.Ended(string(running.Status.Phase)) {
			return running, nil, nil
		}
		ended := endedPod(running)
		why := &problem{reasonPodRefused, fmt.Sprintf("The kubelet ended the pod %s/%s: %s", w.namespace, w.name, endedpods.Words(running.Status.Reason, running.Status.Message))}
		if wait := time.Until(ended.ReplaceAt()); wait > 0 {
			m.wakeAfter(wait)
			return nil, why, nil
		}
		if err := m.pods.remove(running.ObjectMeta); err != nil {
			return nil, why, err
		}
		tries = ended.Tries + 1
	}
	created := w.podObject(tries)
	err = m.pods.create(created)
	switch {
	case errors.Is(err, apiclient.ErrConflict) && tries > 0:
		return nil, endingPod(w), nil
	case errors.Is(err, apiclient.ErrConflict):
		return nil, m.taken("Pod", w), nil
	case err != nil:
		return nil, m.refused("Pod", w, err), nil
	}
	return created, nil, nil
}

// readsWithAnotherImage reports whether a pod that nothing plays in yet reads
// its patterns with the operator's image of another release. That happens when
// the operator and the image of a Sequencer change at the same time, and the
// last operator makes the pod. A program that has started plays on, with the
// list that it has.
//
// It compares the images that the matcher asked for. The one in the pod can
// have another name for good, and then every pod would be replaced. Only a pod
// of an operator that didn't write the annotation is compared by what it has.
// The pod after it has the annotation, so that happens once.
func readsWithAnotherImage(p *pod, next corev1.PodSpec) bool {
	has, wants := readerOf(p.Spec), readerOf(next)
	if asked := p.Annotations[readerAnnotation]; asked != "" {
		has = asked
	}
	if has == "" || wants == "" || has == wants {
		return false
	}
	_, _, read := playsOf(p)
	program, _ := programStatus(p)
	return !read && program.State.Running == nil && restartsOf(p) == 0 && !endedpods.Ended(string(p.Status.Phase))
}

// readerOf returns the image that reads the patterns, or "" for a pod that
// has none.
func readerOf(spec corev1.PodSpec) string {
	for _, each := range spec.InitContainers {
		if each.Name == patternsContainer {
			return each.Image
		}
	}
	return ""
}

func endedPod(p *pod) endedpods.Pod {
	read := endedpods.Pod{
		Phase: string(p.Status.Phase), Reason: p.Status.Reason, Created: p.CreationTimestamp.Time,
		Tries: endedpods.Tries(p.Annotations, triesAnnotation),
	}
	for _, each := range p.Status.Conditions {
		read.Conditions = append(read.Conditions, endedpods.Condition{Type: string(each.Type), Status: string(each.Status), LastTransitionTime: each.LastTransitionTime.Time})
	}
	for _, each := range p.Status.ContainerStatuses {
		if over := each.State.Terminated; over != nil {
			read.Finished = append(read.Finished, over.FinishedAt.Time)
		}
	}
	return read
}

func endingPod(w workload) *problem {
	return &problem{reasonStarting, fmt.Sprintf("The pod %s/%s is ending, and the next one starts after it", w.namespace, w.name)}
}

// taken reports an object that somebody else made. The watch leaves it
// out, so nothing says when it's gone, and a timer asks again.
func (m *matcher) taken(kind string, w workload) *problem {
	m.wakeAfter(matcherRetry)
	return &problem{reasonNameTaken, fmt.Sprintf(
		"The %s %s/%s isn't one that the operator made for this object, and the operator leaves it alone. Delete it, or choose another name", kind, w.namespace, w.name)}
}

func (m *matcher) refused(kind string, w workload, err error) *problem {
	m.wakeAfter(matcherRetry)
	return &problem{reasonPodRefused, fmt.Sprintf("The API server refused the %s %s/%s: %v", kind, w.namespace, w.name, err)}
}

func (m *matcher) removeBoth(claim *resourceClaimObject, running *pod) error {
	var problems []error
	if running != nil && running.DeletionTimestamp == nil {
		problems = append(problems, m.pods.remove(running.ObjectMeta))
	}
	if claim != nil && claim.DeletionTimestamp == nil {
		problems = append(problems, m.claims.remove(claim.ObjectMeta))
	}
	return errors.Join(problems...)
}

// comesFrom reports whether a claim is the one of this owner and this wish,
// and stays.
func (c *resourceClaimObject) comesFrom(owner types.UID, wish string) bool {
	return c != nil && controls(owner, c.ObjectMeta) && c.DeletionTimestamp == nil && c.Annotations[wishAnnotation] == wish
}

// withdraw removes the claim and the pod of an owner that needs none now.
// With keep, it leaves the ones that came from this wish.
func (m *matcher) withdraw(owner types.UID, namespace, name, keep string) (left *pod, kept bool, err error) {
	claim, err := m.claims.get(namespace, name)
	if err != nil {
		return nil, false, err
	}
	running, err := m.pods.get(namespace, name)
	if err != nil {
		return nil, false, err
	}
	if claim != nil && !controls(owner, claim.ObjectMeta) {
		claim = nil
	}
	if running != nil && !controls(owner, running.ObjectMeta) {
		running = nil
	}
	if keep != "" && claim.comesFrom(owner, keep) {
		return running, true, nil
	}
	return nil, false, m.removeBoth(claim, running)
}

// wakeAfter starts a pass after a time, or earlier when another object
// asked for that.
func (m *matcher) wakeAfter(wait time.Duration) {
	at := time.Now().Add(wait)
	if m.later != nil && time.Now().Before(m.laterAt) && !m.laterAt.After(at) {
		return
	}
	if m.later != nil {
		m.later.Stop()
	}
	m.later, m.laterAt = time.AfterFunc(wait, m.wake.signal), at
}

// programCPU is far more than a program uses. The request is its share of
// a busy processor, and a program must wake for each tick, 21 ms apart at
// 120. Late ticks of the sender are late for everybody. On a core that was
// full, ticks were up to 93 ms late with the lowest share (2026-12-29).
// With this one, they were at most 2 ms late beside a pod that requests a
// whole CPU.
const programCPU = "100m"

// programPod has what every program gets: no token, no privileges, and a
// priority below a recording's.
func programPod(program corev1.Container, claim string, requests []resourceapi.DeviceRequest) corev1.PodSpec {
	program.Name = programContainer
	program.SecurityContext = &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
	program.Resources = resources(programCPU, "32Mi", "256Mi")
	for _, each := range requests {
		program.Resources.Claims = append(program.Resources.Claims, corev1.ResourceClaim{Name: "midi", Request: each.Name})
	}
	spec := corev1.PodSpec{
		// The kubelet starts the container again, and the claim keeps its
		// cable meanwhile.
		RestartPolicy: corev1.RestartPolicyAlways, PriorityClassName: programPriority,
		AutomountServiceAccountToken: new(false), EnableServiceLinks: new(false), TerminationGracePeriodSeconds: new(int64(5)),
		SecurityContext: &corev1.PodSecurityContext{SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
		ResourceClaims:  []corev1.PodResourceClaim{{Name: "midi", ResourceClaimName: &claim}},
		Containers:      []corev1.Container{program},
		// A machine with a screen has the taint of media-operator.
		Tolerations: []corev1.Toleration{{Key: "media.liken.sh/player", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule}},
	}
	// The instruments are on this machine, and the music goes on when it
	// loses the API server.
	for _, taint := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{Key: taint, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute})
	}
	return spec
}

func resources(cpu, memory, limit string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(limit)},
	}
}

// deviceRequest asks for the one device that stands for a port.
func deviceRequest(name string, port midiPort) resourceapi.DeviceRequest {
	attributes := attributesOf(port)
	expression := `device.driver == "` + domain + `"`
	for _, each := range []resourceapi.QualifiedName{"node", "device", "direction", "clock"} {
		expression += fmt.Sprintf(" &&\ndevice.attributes[%q].%s == %s", domain, each, strconv.Quote(*attributes[each].StringValue))
	}
	expression += fmt.Sprintf(" &&\ndevice.attributes[%q].port == %d", domain, port.Status.Port)
	return resourceapi.DeviceRequest{Name: name, Exactly: &resourceapi.ExactDeviceRequest{
		DeviceClassName: programClass, AllocationMode: resourceapi.DeviceAllocationModeExactCount, Count: 1,
		Selectors: []resourceapi.DeviceSelector{{CEL: &resourceapi.CELDeviceSelector{Expression: expression}}},
	}}
}

// podTrouble returns why a pod doesn't run, or nil.
func podTrouble(p *pod) *problem {
	name := p.Namespace + "/" + p.Name
	for _, each := range p.Status.Conditions {
		if each.Type == corev1.PodScheduled && each.Status == corev1.ConditionFalse && each.Reason == corev1.PodReasonUnschedulable {
			return &problem{reasonPodRefused, fmt.Sprintf("The scheduler found no machine for the pod %s: %s", name, endedpods.Words("", each.Message))}
		}
	}
	for _, each := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		waiting := each.State.Waiting
		if waiting == nil {
			continue
		}
		detail := endedpods.Words(waiting.Reason, waiting.Message)
		switch waiting.Reason {
		case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull", "RegistryUnavailable":
			return &problem{reasonImagePullFailed, fmt.Sprintf("The kubelet can't pull the image %s: %s", each.Image, detail)}
		case "CreateContainerConfigError", "CreateContainerError", "RunContainerError":
			return &problem{reasonPodRefused, fmt.Sprintf("The kubelet can't start the pod %s: %s", name, detail)}
		}
	}
	for _, each := range p.Status.InitContainerStatuses {
		over := each.State.Terminated
		if over == nil {
			over = each.LastTerminationState.Terminated
		}
		if over != nil && over.ExitCode != 0 && restarting(each) {
			return &problem{reasonContainerRestarting, fmt.Sprintf(
				"The operator's own container %s of the pod %s ended with the exit code %d, and the kubelet starts it again: %s", each.Name, name, over.ExitCode, endedpods.Words(over.Reason, over.Message))}
		}
	}
	program, found := programStatus(p)
	if found && restarting(program) {
		message := fmt.Sprintf("The program of the pod %s ended, and the kubelet starts it again", name)
		for _, state := range []corev1.ContainerState{program.State, program.LastTerminationState} {
			if state.Terminated != nil {
				message = fmt.Sprintf("The program of the pod %s ended with the exit code %d, and the kubelet starts it again", name, state.Terminated.ExitCode)
				break
			}
		}
		return &problem{reasonContainerRestarting, message}
	}
	if !found || program.State.Running == nil {
		return &problem{reasonStarting, fmt.Sprintf("The pod %s is starting", name)}
	}
	return nil
}

func programStatus(p *pod) (corev1.ContainerStatus, bool) {
	at := slices.IndexFunc(p.Status.ContainerStatuses, func(each corev1.ContainerStatus) bool { return each.Name == programContainer })
	if at < 0 {
		return corev1.ContainerStatus{}, false
	}
	return p.Status.ContainerStatuses[at], true
}

// restarting reports whether the container ended and the next one hasn't
// started.
func restarting(program corev1.ContainerStatus) bool {
	return program.State.Terminated != nil || program.State.Waiting != nil && program.State.Waiting.Reason == "CrashLoopBackOff"
}

// restartsOf counts each end of the program in this pod. The kubelet
// raises its own count only when the next container starts, and the notes
// have to end before that.
func restartsOf(p *pod) int {
	program, _ := programStatus(p)
	return endingsOf(program)
}

// endingsOf counts the ends of a container. While the kubelet waits for an
// image, only the last termination says that the container ended.
func endingsOf(container corev1.ContainerStatus) int {
	if restarting(container) || container.State.Waiting != nil && container.LastTerminationState.Terminated != nil {
		return int(container.RestartCount) + 1
	}
	return int(container.RestartCount)
}

// ownImage returns the image that this matcher runs, for the containers
// that run the operator's own program.
func (m *matcher) ownImage() (string, error) {
	if m.image == "" {
		self, err := apiclient.Get[corev1.Pod](m.client, podsPath(m.namespace)+"/"+m.podName)
		if err != nil {
			return "", fmt.Errorf("reading the operator's own pod for its image: %w", err)
		}
		if len(self.Spec.Containers) == 0 {
			return "", errors.New("the operator's own pod has no container")
		}
		m.image = self.Spec.Containers[0].Image
	}
	return m.image, nil
}
