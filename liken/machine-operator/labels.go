package main

// The operator keeps two sets of labels on the running Node: the labels
// of spec.nodeLabels, and the labels that say which hardware the machine
// has (hardwarelabels.go). One patch sets both.
//
// init writes spec.nodeLabels into the k3s drop-in (init/k3s.go), so
// the node registers with them. Registration only adds labels, and the
// kubelet never removes one, so a label deleted from the spec would stay
// on the Node. Each pass therefore patches the Node to match the spec.
//
// The operator removes only labels that it set, never one that a person
// or another controller set. The annotation ownedLabelsAnnotation on the
// Node lists the keys it set, so a key in the annotation but not in the
// spec is one to remove. The hardware labels are not in the annotation,
// because the operator sets them on every Node and never removes one.
// spec.nodeLabels cannot declare them, because its CRD refuses every key
// that starts with liken.sh/.

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// ownedLabelsAnnotation holds the spec's label keys, sorted and joined
// with commas. It is on the Node, not in the Machine's status, so the
// same patch writes it and the labels, and a rewrite of the Machine
// cannot lose it.
const ownedLabelsAnnotation = "liken.sh/node-labels"

// labelStep is the merge patch for the Node, nil when the Node already
// matches the spec and the hardware, and the condition to publish once
// the patch applies.
type labelStep struct {
	patch     []byte
	condition api.Condition

	// subject names what the patch changes, for the message of a failure.
	subject string

	// hardware lists the hardware labels that the patch changes. Each
	// one posts an Event.
	hardware []labelChange
}

// decideNodeLabels returns the merge patch that sets missing and
// changed labels, deletes each label that the annotation lists and the
// spec does not, and updates the annotation. A null value in a merge
// patch deletes the key. It leaves a hardware label that the pass could
// not decide as it is.
func decideNodeLabels(desired map[string]string, hardware hardwareDecision, node *nodeObject) labelStep {
	labels := map[string]any{}
	for key, value := range desired {
		if node.Metadata.Labels[key] != value {
			labels[key] = value
		}
	}
	for owned := range strings.SplitSeq(node.Metadata.Annotations[ownedLabelsAnnotation], ",") {
		if owned == "" {
			continue
		}
		if _, still := desired[owned]; still {
			continue
		}
		if _, present := node.Metadata.Labels[owned]; present {
			labels[owned] = nil
		}
	}
	changes := hardware.changes(node)
	for _, c := range changes {
		labels[c.label.key] = c.to
	}

	annotations := map[string]any{}
	ownedNow := strings.Join(slices.Sorted(maps.Keys(desired)), ",")
	if ownedNow != node.Metadata.Annotations[ownedLabelsAnnotation] {
		if ownedNow == "" {
			annotations[ownedLabelsAnnotation] = nil
		} else {
			annotations[ownedLabelsAnnotation] = ownedNow
		}
	}

	condition := api.Condition{Type: "NodeLabelsApplied", Status: api.ConditionTrue, Reason: "Applied",
		Message: fmt.Sprintf("The Node has all %d declared labels", len(desired))}
	if len(desired) == 0 {
		condition = api.Condition{Type: "NodeLabelsApplied", Status: api.ConditionTrue, Reason: "NothingDeclared",
			Message: "No node labels are declared"}
	}

	if len(labels) == 0 && len(annotations) == 0 {
		return labelStep{condition: condition}
	}
	metadata := map[string]any{}
	subject := "annotation " + ownedLabelsAnnotation
	if len(labels) > 0 {
		metadata["labels"] = labels
		subject = "labels " + strings.Join(slices.Sorted(maps.Keys(labels)), ", ")
	}
	if len(annotations) > 0 {
		metadata["annotations"] = annotations
	}
	patch, _ := json.Marshal(map[string]any{"metadata": metadata})
	return labelStep{patch: patch, condition: condition, subject: subject, hardware: changes}
}

// carryOutNodeLabels applies the step's patch to the Node. When the
// patch fails, it returns a False condition, and the next pass decides
// again from a fresh read of the Node. After the patch applies, it posts
// an Event for each hardware label that changed.
func carryOutNodeLabels(c *apiclient.Client, name string, step labelStep, notes machineEvents) api.Condition {
	if step.patch == nil {
		return step.condition
	}
	if err := kubernetes.PatchJSON(c, nodesPath+"/"+name, step.patch); err != nil {
		return api.Condition{Type: "NodeLabelsApplied", Status: api.ConditionFalse, Reason: "ApplyFailed",
			Message: fmt.Sprintf("Cannot set the %s of the Node: %v", step.subject, err)}
	}
	for _, change := range step.hardware {
		notes.normal(reasonHardwareLabelChanged, change.message())
	}
	return step.condition
}
