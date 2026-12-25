package main

import (
	"maps"
	"slices"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// trimPod keeps what says which Database a pod mounts, where it runs, and
// whether it is ready. No selector finds the pods with a volume of this
// driver, so the operator watches every pod, and keeps only the metadata of
// the others.
func trimPod(obj *unstructured.Unstructured) {
	unstructured.RemoveNestedField(obj.Object, "metadata", "annotations")
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	node, _, _ := unstructured.NestedString(obj.Object, "spec", "nodeName")
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	list, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "spec", "volumes")
	states, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "status", "conditions")
	delete(obj.Object, "spec")
	delete(obj.Object, "status")

	all, _ := list.([]any)
	volumes := slices.DeleteFunc(slices.Clone(all), func(v any) bool {
		volume, _ := v.(map[string]any)
		driver, _, _ := unstructured.NestedString(volume, "csi", "driver")
		return driver != sqlite.Group
	})
	if len(volumes) == 0 {
		return
	}
	conditions, _ := states.([]any)
	conditions = slices.DeleteFunc(slices.Clone(conditions), func(c any) bool {
		fields, _ := c.(map[string]any)
		return fields["type"] != string(core.PodReady)
	})
	obj.Object["spec"] = map[string]any{"nodeName": node, "volumes": volumes}
	obj.Object["status"] = map[string]any{"phase": phase, "conditions": conditions}
}

func mountsDatabase(obj any) bool {
	p, err := informer.Convert[core.Pod](obj)
	if err != nil {
		informer.Report("a possible pod of a Database", err)
		return true
	}
	return slices.ContainsFunc(p.Spec.Volumes, func(v core.Volume) bool { return v.CSI != nil && v.CSI.Driver == sqlite.Group })
}

func podChanged(a, b core.Pod) bool {
	return a.Spec.NodeName != b.Spec.NodeName || ended(a) != ended(b) || podReady(a) != podReady(b) || !maps.Equal(a.Labels, b.Labels)
}

// ended reports whether no container of the pod runs again.
func ended(p core.Pod) bool {
	return p.Status.Phase == core.PodSucceeded || p.Status.Phase == core.PodFailed
}

func podReady(p core.Pod) bool {
	return slices.ContainsFunc(p.Status.Conditions, func(c core.PodCondition) bool {
		return c.Type == core.PodReady && c.Status == core.ConditionTrue
	})
}

// mounted gives the names of the Databases that a pod mounts. They are in the
// namespace of the pod.
func mounted(p core.Pod) (names []types.NamespacedName) {
	for _, v := range p.Spec.Volumes {
		if v.CSI != nil && v.CSI.Driver == sqlite.Group && v.CSI.VolumeAttributes["database"] != "" {
			names = append(names, types.NamespacedName{Namespace: p.Namespace, Name: v.CSI.VolumeAttributes["database"]})
		}
	}
	return names
}
