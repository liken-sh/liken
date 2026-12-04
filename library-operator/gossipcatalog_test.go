package main

import (
	"slices"
	"testing"
	"time"
)

// gossipMember is a running member pod of the catalog store with an
// agent. A member built by this operator has a certificate volume, and a
// member from an older operator has none.
func gossipMember(name string, certified bool) Pod {
	pod := Pod{Metadata: ObjectMeta{Name: name, Namespace: testLibraryNamespace,
		Labels: map[string]string{memberLabelKey: memberLabelValue}},
		Spec:   PodSpec{Containers: []Container{{Name: catalogContainer}}},
		Status: PodStatus{Phase: podRunning}}
	if certified {
		applyGossip(testLibraryNamespace, &pod.Metadata, &pod.Spec, defaultGossipSettings())
	}
	return pod
}

// fakeFacts are the signer's facts a test states.
type fakeFacts struct {
	isServed bool
}

func (f fakeFacts) served() bool { return f.isServed }
func (f fakeFacts) listed() bool { return true }

func TestGossipSecuredTakesTheFirstReasonThatApplies(t *testing.T) {
	now := time.Now()
	waiting := gossipMember("screen", true)
	waiting.Status.Phase = podPending
	waiting.Spec.NodeName = "node-a"
	waiting.Metadata.CreationTimestamp = now.Add(-3 * time.Minute)
	mutual := []Pod{gossipMember("copy-0", true)}
	refused := gossipMember("copy-0", true)
	refused.Metadata.Annotations = map[string]string{
		refusedAnnotation(gossipCatalogStore): "SigningFailed " + now.UTC().Format(time.RFC3339)}
	ending := gossipMember("copy-0", true)
	ending.Metadata.Annotations = map[string]string{
		notBeforeAnnotation(gossipProgressStore): now.Add(-100 * time.Hour).UTC().Format(time.RFC3339),
		notAfterAnnotation(gossipProgressStore):  now.Add(time.Hour).UTC().Format(time.RFC3339)}
	older := gossipMember("copy-1", false)
	ended := gossipMember("walk", false)
	ended.Status.Phase = podSucceeded
	tests := []struct {
		name    string
		facts   gossipAuthorityFacts
		members []Pod
		reason  string
	}{
		{"no signer", nil, mutual, gossipReasonCertificatesUnavailable},
		{"not served", fakeFacts{}, mutual, gossipReasonCertificatesUnavailable},
		{"a refusal", fakeFacts{isServed: true}, []Pod{refused}, gossipReasonCertificateDenied},
		{"a pod waits", fakeFacts{isServed: true}, append(slices.Clone(mutual), waiting), gossipReasonCertificatePending},
		{"a certificate near its end", fakeFacts{isServed: true}, []Pod{ending}, gossipReasonCertificatePending},
		{"a member from an older operator", fakeFacts{isServed: true}, append(slices.Clone(mutual), older), gossipReasonPlaintextMember},
		{"an ended member from an older operator", fakeFacts{isServed: true}, append(slices.Clone(mutual), ended), gossipReasonMutualTLS},
		{"secured", fakeFacts{isServed: true}, mutual, gossipReasonMutualTLS},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Metadata.Namespace = testLibraryNamespace
			o := &operator{gossip: defaultGossipSettings(), authority: test.facts}
			condition, _ := o.gossipCondition(catalog, test.members, now)
			if condition.Reason != test.reason {
				t.Errorf("reason = %s (%s), want %s", condition.Reason, condition.Message, test.reason)
			}
		})
	}
}

// The condition names the time it next changes on its own, so the pass
// wakes then: when a pod's wait for its certificate passes 2 minutes, and
// when a certificate comes near its end.
func TestGossipSecuredNamesWhenItNextChanges(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	waiting := gossipMember("screen", true)
	waiting.Status.Phase = podPending
	waiting.Spec.NodeName = "node-a"
	waiting.Metadata.CreationTimestamp = now.Add(-time.Minute)
	issued := gossipMember("copy-0", true)
	notAfter := now.Add(100 * time.Hour)
	// A leaf of 60 hours, issued under a setting that has since changed:
	// it is near its end 10 hours before notAfter.
	issued.Metadata.Annotations = map[string]string{
		notBeforeAnnotation(gossipCatalogStore): notAfter.Add(-60 * time.Hour).UTC().Format(time.RFC3339),
		notAfterAnnotation(gossipCatalogStore):  notAfter.UTC().Format(time.RFC3339)}
	tests := []struct {
		name    string
		members []Pod
		want    time.Time
	}{
		{"a pod waits", []Pod{issued, waiting}, now.Add(time.Minute)},
		{"a certificate", []Pod{issued}, notAfter.Add(-10 * time.Hour)},
		{"nothing to wait on", []Pod{gossipMember("copy-0", true)}, time.Time{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Metadata.Namespace = testLibraryNamespace
			o := &operator{gossip: defaultGossipSettings(), authority: fakeFacts{isServed: true}}
			if _, due := o.gossipCondition(catalog, test.members, now); !due.Equal(test.want) {
				t.Errorf("due = %s, want %s", due, test.want)
			}
		})
	}
}

// A pod waits for its certificate only while the signer has issued none
// for a store whose volume it has. A Pending pod with its certificates
// waits on something else, which other conditions report.
func TestOnlyAPodWithNoCertificateWaitsForOne(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	pending := func(annotations map[string]string) Pod {
		pod := gossipMember("screen", true)
		pod.Status.Phase = podPending
		pod.Spec.NodeName = "node-a"
		pod.Metadata.CreationTimestamp = now.Add(-time.Hour)
		pod.Metadata.Annotations = annotations
		return pod
	}
	tests := []struct {
		name    string
		pod     Pod
		waiting bool
	}{
		{"no certificate", pending(nil), true},
		{"a certificate issued", pending(map[string]string{
			notAfterAnnotation(gossipCatalogStore): now.Add(time.Hour).UTC().Format(time.RFC3339)}), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, waiting, _ := waitingForCertificate(testLibraryNamespace, []Pod{test.pod}, now); waiting != test.waiting {
				t.Errorf("waiting = %v, want %v", waiting, test.waiting)
			}
		})
	}
}
