package main

import (
	"slices"
	"testing"
	"time"
)

// gossipMember is a running member pod in a mode. A copy carries the
// store label. An empty mode is a pod with no label, from an older
// operator.
func gossipMember(name string, copy bool, mode gossipMode) Pod {
	labels := map[string]string{memberLabelKey: memberLabelValue}
	if copy {
		labels[storeLabelKey] = catalogStoreLabelValue
	}
	if mode != "" {
		labels[gossipModeLabelKey] = string(mode)
	}
	return Pod{Metadata: ObjectMeta{Name: name, Namespace: testLibraryNamespace, Labels: labels},
		Status: PodStatus{Phase: podRunning}}
}

// The plan is derived from the labels alone, so the plan a restarted
// operator derives from the same members is the plan of each row.
func TestTheSwitchMovesThroughItsThreeSteps(t *testing.T) {
	const (
		P = gossipPlaintext
		X = gossipPermissive
		M = gossipMutualTLS
	)
	tests := []struct {
		name   string
		target gossipMode
		copies []gossipMode
		others []gossipMode
		step   int
		copy   gossipMode
		other  gossipMode
		status gossipMode
	}{
		{"an upgrade from an older operator", M, []gossipMode{"", ""}, []gossipMode{""}, 1, X, P, P},
		{"one copy permissive", M, []gossipMode{X, P}, []gossipMode{P}, 1, X, P, X},
		{"every copy permissive", M, []gossipMode{X, X}, []gossipMode{P, P}, 2, X, M, X},
		{"a plaintext Job still runs", M, []gossipMode{X, X}, []gossipMode{M, P}, 2, X, M, X},
		{"no plaintext member", M, []gossipMode{X, X}, []gossipMode{M}, 3, M, M, X},
		{"one copy moved on", M, []gossipMode{M, X}, []gossipMode{M}, 3, M, M, X},
		{"switched", M, []gossipMode{M, M}, []gossipMode{M}, 0, M, M, M},
		{"back to plaintext", P, []gossipMode{M, M}, []gossipMode{M}, 1, X, M, M},
		{"back, copies permissive", P, []gossipMode{X, X}, []gossipMode{M}, 2, X, P, X},
		{"back, no member in TLS", P, []gossipMode{X, X}, []gossipMode{P}, 3, P, P, X},
		{"plaintext", P, []gossipMode{P}, []gossipMode{P}, 0, P, P, P},
		{"no members", M, nil, nil, 0, M, M, M},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var members []Pod
			for index, mode := range test.copies {
				members = append(members, gossipMember("copy-"+string(rune('0'+index)), true, mode))
			}
			for index, mode := range test.others {
				members = append(members, gossipMember("other-"+string(rune('0'+index)), false, mode))
			}
			plan := planGossip(test.target, members)
			if plan.step != test.step || plan.copies != test.copy || plan.others != test.other || plan.status != test.status {
				t.Errorf("plan = step %d, copies %s, others %s, status %s; want step %d, copies %s, others %s, status %s",
					plan.step, plan.copies, plan.others, plan.status, test.step, test.copy, test.other, test.status)
			}
		})
	}
}

// No copy moves to MutualTLS while any member runs Plaintext, whatever
// mix of modes the members run.
func TestNoCopyRunsMutualTLSBesideAPlaintextMember(t *testing.T) {
	modes := []gossipMode{gossipPlaintext, gossipPermissive, gossipMutualTLS}
	for _, target := range []gossipMode{gossipMutualTLS, gossipPlaintext} {
		for _, copyMode := range modes {
			for _, otherMode := range modes {
				members := []Pod{gossipMember("copy-0", true, copyMode), gossipMember("screen", false, otherMode)}
				plan := planGossip(target, members)
				plaintext := copyMode == gossipPlaintext || otherMode == gossipPlaintext
				if plaintext && plan.copies == gossipMutualTLS {
					t.Errorf("target %s, copy %s, other %s: copies move to MutualTLS beside a plaintext member",
						target, copyMode, otherMode)
				}
				tls := copyMode == gossipMutualTLS || otherMode == gossipMutualTLS
				if tls && plan.copies == gossipPlaintext {
					t.Errorf("target %s, copy %s, other %s: copies move to Plaintext beside a MutualTLS member",
						target, copyMode, otherMode)
				}
			}
		}
	}
}

func TestAnEndedMemberDoesNotHoldTheSwitch(t *testing.T) {
	ended := gossipMember("walk", false, gossipPlaintext)
	ended.Status.Phase = podSucceeded
	plan := planGossip(gossipMutualTLS, []Pod{gossipMember("copy-0", true, gossipPermissive), ended})
	if plan.step != 3 {
		t.Errorf("step = %d, want 3", plan.step)
	}
}

func TestTheSwitchMessageNamesTheStepAndTheMembersLeft(t *testing.T) {
	plan := planGossip(gossipMutualTLS, []Pod{
		gossipMember("copy-1", true, gossipPlaintext), gossipMember("copy-0", true, gossipPermissive)})
	want := "switching to MutualTLS, step 1 of 3: each durable copy moves to Permissive; waiting on copy-1"
	if got := plan.describe(); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

// fakeFacts are the signer's facts a test states.
type fakeFacts struct {
	isServed bool
}

func (f fakeFacts) served() bool { return f.isServed }
func (f fakeFacts) listed() bool { return true }

func TestGossipSecuredTakesTheFirstReasonThatApplies(t *testing.T) {
	now := time.Now()
	waiting := gossipMember("screen", false, gossipMutualTLS)
	waiting.Status.Phase = podPending
	waiting.Spec.NodeName = "node-a"
	waiting.Metadata.CreationTimestamp = now.Add(-3 * time.Minute)
	waiting.Spec.Volumes = []Volume{gossipCertificateVolumeSource(gossipCatalogStore, defaultGossipSettings())}
	mutual := []Pod{gossipMember("copy-0", true, gossipMutualTLS)}
	refused := gossipMember("copy-0", true, gossipMutualTLS)
	refused.Metadata.Annotations = map[string]string{
		refusedAnnotation(gossipCatalogStore): "SigningFailed " + now.UTC().Format(time.RFC3339)}
	ending := gossipMember("copy-0", true, gossipMutualTLS)
	ending.Metadata.Annotations = map[string]string{
		notBeforeAnnotation(gossipProgressStore): now.Add(-100 * time.Hour).UTC().Format(time.RFC3339),
		notAfterAnnotation(gossipProgressStore):  now.Add(time.Hour).UTC().Format(time.RFC3339)}
	tests := []struct {
		name    string
		target  gossipMode
		facts   gossipAuthorityFacts
		members []Pod
		reason  string
	}{
		{"no signer", gossipMutualTLS, nil, nil, gossipReasonCertificatesUnavailable},
		{"not served", gossipMutualTLS, fakeFacts{}, nil, gossipReasonCertificatesUnavailable},
		{"a refusal", gossipMutualTLS, fakeFacts{isServed: true}, []Pod{refused}, gossipReasonCertificateDenied},
		{"a pod waits", gossipMutualTLS, fakeFacts{isServed: true}, append(slices.Clone(mutual), waiting), gossipReasonCertificatePending},
		{"a certificate near its end", gossipMutualTLS, fakeFacts{isServed: true}, []Pod{ending}, gossipReasonCertificatePending},
		{"a switch", gossipMutualTLS, fakeFacts{isServed: true}, []Pod{gossipMember("copy-0", true, gossipPlaintext)}, gossipReasonSwitching},
		{"plaintext chosen", gossipPlaintext, fakeFacts{}, []Pod{gossipMember("copy-0", true, gossipPlaintext)}, gossipReasonPlaintext},
		{"secured", gossipMutualTLS, fakeFacts{isServed: true}, mutual, gossipReasonMutualTLS},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Metadata.Namespace = testLibraryNamespace
			catalog.Spec.Gossip.Mode = test.target
			o := &operator{gossip: defaultGossipSettings(), authority: test.facts}
			o.planGossipModes(map[string][]*NamespaceCatalog{testLibraryNamespace: {catalog}}, test.members)
			condition, _, _ := o.gossipCondition(catalog, test.members, now)
			if condition.Reason != test.reason {
				t.Errorf("reason = %s (%s), want %s", condition.Reason, condition.Message, test.reason)
			}
		})
	}
}

// While no signer serves certificates, a plaintext namespace stays in
// plaintext, and a namespace that has started a switch continues it.
func TestAMissingSignerNeverMovesANamespaceBack(t *testing.T) {
	tests := []struct {
		name    string
		members []Pod
		copies  gossipMode
		status  gossipMode
	}{
		{"plaintext stays", []Pod{gossipMember("copy-0", true, gossipPlaintext)}, gossipPlaintext, gossipPlaintext},
		{"a switch continues", []Pod{gossipMember("copy-0", true, gossipPermissive)}, gossipMutualTLS, gossipPermissive},
		{"a new namespace starts in plaintext", nil, gossipPlaintext, gossipPlaintext},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Metadata.Namespace = testLibraryNamespace
			o := &operator{gossip: defaultGossipSettings()}
			o.planGossipModes(map[string][]*NamespaceCatalog{testLibraryNamespace: {catalog}}, test.members)
			if got := o.gossipModeFor(testLibraryNamespace, true); got != test.copies {
				t.Errorf("copies = %s, want %s", got, test.copies)
			}
			if _, status, _ := o.gossipCondition(catalog, test.members, time.Now()); status.Mode != test.status {
				t.Errorf("status = %s, want %s", status.Mode, test.status)
			}
		})
	}
}

func TestANamespaceWithNoPlanTakesTheDefault(t *testing.T) {
	tests := []struct {
		facts gossipAuthorityFacts
		want  gossipMode
	}{
		{nil, gossipPlaintext},
		{fakeFacts{isServed: true}, gossipMutualTLS},
	}
	for _, test := range tests {
		o := &operator{gossip: defaultGossipSettings(), authority: test.facts}
		if got := o.gossipModeFor("elsewhere", false); got != test.want {
			t.Errorf("mode = %s, want %s", got, test.want)
		}
	}
}

// A Job between its pods runs no pod, and its next pod starts in the mode
// of its template, so an unfinished Job counts as a member in that mode.
func TestAnUnfinishedJobHoldsTheSwitch(t *testing.T) {
	suspended := true
	job := func(name string, mode gossipMode, done bool) Job {
		held := Job{Metadata: ObjectMeta{Name: name, Namespace: testLibraryNamespace}}
		held.Spec.Template.Metadata.Labels = map[string]string{gossipModeLabelKey: string(mode)}
		held.Spec.Template.Spec.Containers = []Container{{Name: string(gossipCatalogStore)}}
		if done {
			held.Status.Conditions = []JobCondition{{Type: jobComplete, Status: ConditionTrue}}
		}
		return held
	}
	tests := []struct {
		name string
		jobs []Job
		step int
	}{
		{"a Job with no running pod", []Job{job("walk", gossipPlaintext, false)}, 2},
		{"a finished Job", []Job{job("walk", gossipPlaintext, true)}, 3},
		{"a Job in the new mode", []Job{job("walk", gossipMutualTLS, false)}, 3},
		{"a suspended Job", func() []Job {
			held := job("walk", gossipPlaintext, false)
			held.Spec.Suspend = &suspended
			return []Job{held}
		}(), 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			members := append([]Pod{gossipMember("copy-0", true, gossipPermissive)}, jobMembers(test.jobs)...)
			if plan := planGossip(gossipMutualTLS, members); plan.step != test.step {
				t.Errorf("step = %d (%v), want %d", plan.step, plan.left, test.step)
			}
		})
	}
}

// The condition names the time it next changes on its own, so the pass
// wakes then: when a pod's wait for its certificate passes 2 minutes, and
// when a certificate comes near its end.
func TestGossipSecuredNamesWhenItNextChanges(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	waiting := gossipMember("screen", false, gossipMutualTLS)
	waiting.Status.Phase = podPending
	waiting.Spec.NodeName = "node-a"
	waiting.Metadata.CreationTimestamp = now.Add(-time.Minute)
	waiting.Spec.Volumes = []Volume{gossipCertificateVolumeSource(gossipCatalogStore, defaultGossipSettings())}
	issued := gossipMember("copy-0", true, gossipMutualTLS)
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
		{"nothing to wait on", []Pod{gossipMember("copy-0", true, gossipMutualTLS)}, time.Time{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := housekeepingCatalog()
			catalog.Metadata.Namespace = testLibraryNamespace
			o := &operator{gossip: defaultGossipSettings(), authority: fakeFacts{isServed: true}}
			o.planGossipModes(map[string][]*NamespaceCatalog{testLibraryNamespace: {catalog}}, test.members)
			if _, _, due := o.gossipCondition(catalog, test.members, now); !due.Equal(test.want) {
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
		pod := gossipMember("screen", false, gossipMutualTLS)
		pod.Status.Phase = podPending
		pod.Spec.NodeName = "node-a"
		pod.Metadata.CreationTimestamp = now.Add(-time.Hour)
		pod.Spec.Volumes = []Volume{gossipCertificateVolumeSource(gossipCatalogStore, defaultGossipSettings())}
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
