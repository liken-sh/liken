package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/catalog"
	"github.com/liken-sh/liken/astrophotography-operator/promote"
)

func int32p(v int32) *int32 { return &v }

func float(v float64) *float64 { return &v }

func TestAFrameCountsTowardASequenceByItsSettings(t *testing.T) {
	frame := catalog.Settings{Filter: "Red", ExposureSeconds: 0.5, Binning: 2, Gain: float(100), Offset: float(10)}
	cases := []struct {
		name     string
		sequence astrophotography.Sequence
		want     bool
	}{
		{"every field the same",
			astrophotography.Sequence{Filter: "Red", Exposure: "500ms", Binning: int32p(2), Gain: int32p(100), Offset: int32p(10)}, true},
		{"only the exposure and the binning stated", astrophotography.Sequence{Exposure: "0.5s", Binning: int32p(2)}, true},
		{"no binning, which asks for 1x1", astrophotography.Sequence{Exposure: "0.5s"}, false},
		{"a filter with a space at its end", astrophotography.Sequence{Filter: "Red ", Exposure: "500ms", Binning: int32p(2)}, true},
		{"another filter", astrophotography.Sequence{Filter: "Green", Exposure: "500ms"}, false},
		{"another exposure", astrophotography.Sequence{Filter: "Red", Exposure: "1s"}, false},
		{"another binning", astrophotography.Sequence{Exposure: "500ms", Binning: int32p(1)}, false},
		{"another gain", astrophotography.Sequence{Exposure: "500ms", Gain: int32p(200)}, false},
		{"an exposure that does not parse", astrophotography.Sequence{Exposure: "soon"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countsToward(c.sequence, frame); got != c.want {
				t.Errorf("countsToward = %v, want %v", got, c.want)
			}
		})
	}
	// The driver of a camera with no CCD_BINNING property still writes an
	// XBINNING of 1, and the Job records 1 for a header with none.
	noGain := catalog.Settings{ExposureSeconds: 0.5, Binning: 1}
	if !countsToward(astrophotography.Sequence{Exposure: "500ms"}, noGain) {
		t.Error("a frame of a camera that cannot bin does not count toward a sequence that sets no binning, want it to count")
	}
	if countsToward(astrophotography.Sequence{Exposure: "500ms", Gain: int32p(100)}, noGain) {
		t.Error("a frame with no GAIN counts toward a sequence that sets one, want it not to count")
	}
}

func TestSequenceProgress(t *testing.T) {
	l := astrophotography.Sequence{Filter: "L", Exposure: "300s", Count: 10}
	r := astrophotography.Sequence{Filter: "R", Exposure: "300s", Count: 5}
	minutes := astrophotography.Sequence{Filter: "L", Exposure: "5m", Count: 10}
	unbinned := astrophotography.Sequence{Filter: "L", Exposure: "300s", Count: 10, Binning: int32p(1)}
	gain := func(s astrophotography.Sequence, gain int32) astrophotography.Sequence { s.Gain = &gain; return s }
	offset := func(s astrophotography.Sequence, offset int32) astrophotography.Sequence {
		s.Offset = &offset
		return s
	}
	anyFilter := astrophotography.Sequence{Exposure: "300s", Count: 10}
	atGain := func(gain float64, frames int32) catalog.Total {
		return catalog.Total{Settings: catalog.Settings{Filter: "L", ExposureSeconds: 300, Binning: 1, Gain: &gain, Offset: float(10)}, Frames: frames}
	}
	total := func(filter string, frames int32) catalog.Total {
		return catalog.Total{Settings: catalog.Settings{Filter: filter, ExposureSeconds: 300, Binning: 1}, Frames: frames}
	}
	cases := []struct {
		name      string
		spec      []astrophotography.Sequence
		stored    []astrophotography.SequenceProgress
		totals    []catalog.Total
		truncated bool
		want      []astrophotography.SequenceProgress
	}{
		{"pending drops by the frames archived since the last report",
			[]astrophotography.Sequence{l}, []astrophotography.SequenceProgress{{Sequence: l, Archived: 2, Pending: 3}},
			[]catalog.Total{total("L", 4)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 4, Pending: 1}}},
		{"pending never goes below zero",
			[]astrophotography.Sequence{l}, nil, []catalog.Total{total("L", 4)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 4}}},
		{"a new count keeps the counts of its settings",
			[]astrophotography.Sequence{{Filter: "L", Exposure: "300s", Count: 20}},
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 4, Pending: 1}}, []catalog.Total{total("L", 4)}, false,
			[]astrophotography.SequenceProgress{{Sequence: astrophotography.Sequence{Filter: "L", Exposure: "300s", Count: 20}, Archived: 4, Pending: 1}}},
		{"a frame that matches no sequence counts nowhere",
			[]astrophotography.Sequence{l}, nil, []catalog.Total{total("H", 9)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l}}},
		{"a truncated report keeps the count of a sequence it does not hold",
			[]astrophotography.Sequence{l, r}, []astrophotography.SequenceProgress{{Sequence: l, Archived: 1}, {Sequence: r, Archived: 3}},
			[]catalog.Total{total("L", 2)}, true,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 2}, {Sequence: r, Archived: 3}}},
		{"an exposure written another way keeps the counts",
			[]astrophotography.Sequence{minutes}, []astrophotography.SequenceProgress{{Sequence: l, Archived: 4, Pending: 1}}, nil, true,
			[]astrophotography.SequenceProgress{{Sequence: minutes, Archived: 4, Pending: 1}}},
		{"frames count toward the sequence that names their gain",
			[]astrophotography.Sequence{l, gain(l, 100)}, nil, []catalog.Total{atGain(0, 4), atGain(100, 5)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 4}, {Sequence: gain(l, 100), Archived: 5}}},
		{"frames count toward the sequence that names their offset",
			[]astrophotography.Sequence{l, offset(l, 10)}, nil, []catalog.Total{atGain(0, 4)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l}, {Sequence: offset(l, 10), Archived: 4}}},
		{"frames count toward the sequence that names their filter",
			[]astrophotography.Sequence{anyFilter, l}, nil, []catalog.Total{total("L", 4)}, false,
			[]astrophotography.SequenceProgress{{Sequence: anyFilter}, {Sequence: l, Archived: 4}}},
		// The Camera's own gain is 100 too, so the frames of both
		// sequences are the same.
		{"frames beyond the count of the sequence that names their gain count toward the other",
			[]astrophotography.Sequence{l, gain(l, 100)}, nil, []catalog.Total{atGain(100, 13)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 3}, {Sequence: gain(l, 100), Archived: 10}}},
		{"frames beyond every count stay with the sequence that names their gain",
			[]astrophotography.Sequence{l, gain(l, 100)}, nil, []catalog.Total{atGain(100, 23)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 10}, {Sequence: gain(l, 100), Archived: 13}}},
		{"a binning of 1 is the same as no binning",
			[]astrophotography.Sequence{unbinned}, []astrophotography.SequenceProgress{{Sequence: l, Archived: 4, Pending: 1}}, nil, true,
			[]astrophotography.SequenceProgress{{Sequence: unbinned, Archived: 4, Pending: 1}}},
		{"equal sequences take the archived and pending frames in order",
			[]astrophotography.Sequence{l, r, l}, []astrophotography.SequenceProgress{{Sequence: l, Archived: 2, Pending: 8}, {Sequence: r}, {Sequence: l, Pending: 4}},
			[]catalog.Total{total("L", 11)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 10}, {Sequence: r}, {Sequence: l, Archived: 1, Pending: 3}}},
		{"the last of equal sequences keeps the frames beyond their counts",
			[]astrophotography.Sequence{l, l}, nil, []catalog.Total{total("L", 23)}, false,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 10}, {Sequence: l, Archived: 13}}},
		{"a truncated report keeps the counts of equal sequences it does not hold",
			[]astrophotography.Sequence{r, r}, []astrophotography.SequenceProgress{{Sequence: r, Archived: 5}, {Sequence: r, Archived: 2, Pending: 1}},
			[]catalog.Total{total("L", 2)}, true,
			[]astrophotography.SequenceProgress{{Sequence: r, Archived: 5}, {Sequence: r, Archived: 2, Pending: 1}}},
		{"a sequence split in two keeps its frames",
			[]astrophotography.Sequence{r, r}, []astrophotography.SequenceProgress{{Sequence: r, Archived: 7}}, nil, true,
			[]astrophotography.SequenceProgress{{Sequence: r, Archived: 5}, {Sequence: r, Archived: 2}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sequenceProgress(c.spec, c.stored, c.totals, c.truncated); !reflect.DeepEqual(got, c.want) {
				t.Errorf("sequenceProgress = %+v, want %+v", got, c.want)
			}
		})
	}
}

// When no outbox holds a frame of the target, no frame is pending. A
// count can stay above that when a frame's settings match another
// sequence than the one that asked for it. The target would then stop
// before it has every frame.
func TestAReportThatEmptiesTheOutboxesLeavesNothingPending(t *testing.T) {
	l := astrophotography.Sequence{Filter: "L", Exposure: "300s", Count: 5}
	r := astrophotography.Sequence{Filter: "R", Exposure: "300s", Count: 5}
	edited := astrophotography.Sequence{Filter: "L", Exposure: "600s", Count: 5}
	cases := []struct {
		name   string
		spec   []astrophotography.Sequence
		stored []astrophotography.SequenceProgress
		frames int32
		want   []astrophotography.SequenceProgress
	}{
		{"equal sequences that each hold the counts of both",
			[]astrophotography.Sequence{l, r, l},
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 3, Pending: 1}, {Sequence: r}, {Sequence: l, Archived: 3, Pending: 1}}, 4,
			[]astrophotography.SequenceProgress{{Sequence: l, Archived: 4}, {Sequence: r}, {Sequence: l}}},
		{"an exposure edited during the frame",
			[]astrophotography.Sequence{edited}, []astrophotography.SequenceProgress{{Sequence: edited, Pending: 1}}, 1,
			[]astrophotography.SequenceProgress{{Sequence: edited}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m42 := target("m42", c.spec...)
			m42.Status.Sequences = c.stored
			m42.Status.Outboxes = []astrophotography.OutboxFrames{{ClaimName: "frames", Pending: 1}}
			totals := []catalog.Total{{Settings: catalog.Settings{Filter: "L", ExposureSeconds: 300, Binning: 1}, Frames: c.frames}}

			promotionResult{number: 1, claim: "frames", pending: 1, report: &promote.Report{Totals: totals, Promoted: 1}}.apply(m42)

			if !reflect.DeepEqual(m42.Status.Sequences, c.want) || len(m42.Status.Outboxes) != 0 {
				t.Errorf("the sequences are %+v and the outboxes %+v, want %+v and no outboxes", m42.Status.Sequences, m42.Status.Outboxes, c.want)
			}
		})
	}
}

func TestAJobNameIsADNSLabel(t *testing.T) {
	cases := []struct{ target, want string }{
		{"m42", "m42-promote-3"},
		{strings.Repeat("a", 60), strings.Repeat("a", 44) + "-11ee3912-promote-3"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			if got := promotionJobName(c.target, 3); got != c.want || len(got) > maxJobName {
				t.Errorf("promotionJobName = %q, want %q", got, c.want)
			}
		})
	}
}

// The loop copies a failure's reason into ArchiveAvailable, so the two
// packages must spell each reason the same way.
func TestReportFailureReasonsAreArchiveAvailableReasons(t *testing.T) {
	got := []string{promote.ReasonCopyFailed, promote.ReasonVerifyFailed, promote.ReasonNameConflict}
	want := []string{astrophotography.ReasonCopyFailed, astrophotography.ReasonVerifyFailed, astrophotography.ReasonNameConflict}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the report's reasons are %v, want %v", got, want)
	}
}

// A Job that succeeded with a report that does not decode is a failure,
// and the loop does not wait for another report.
func TestAReportThatDoesNotDecodeIsAFailure(t *testing.T) {
	job := jobObject{}
	job.Metadata.Name = "m42-promote-1"
	pod := podObject{}
	pod.Metadata.Labels = map[string]string{labelPromotionJob: "m42-promote-1"}
	pod.Status.ContainerStatuses = []containerStatus{{Name: promoteContainer, State: containerState{Terminated: &terminated{Message: "{"}}}}

	result, ready := resultOf(job, 1, true, []podObject{pod})

	if !ready || result.report != nil || !strings.HasPrefix(result.failure, "The report of the promotion Job m42-promote-1 does not decode") {
		t.Errorf("resultOf = %+v, ready %v, want a failure that starts with the report of the promotion Job m42-promote-1 and no report", result, ready)
	}
}

// A Job's pods include the failed attempts, and only the pod that
// succeeded has the report.
func TestTheReportIsInThePodThatSucceeded(t *testing.T) {
	job := jobObject{}
	job.Metadata.Name = "m42-promote-1"
	attempt := func(exitCode int32, message string) podObject {
		pod := podObject{}
		pod.Metadata.Labels = map[string]string{labelPromotionJob: "m42-promote-1"}
		pod.Status.ContainerStatuses = []containerStatus{{Name: promoteContainer,
			State: containerState{Terminated: &terminated{ExitCode: exitCode, Message: message}}}}
		return pod
	}
	other := attempt(0, `{"promoted":9}`)
	other.Metadata.Labels[labelPromotionJob] = "m43-promote-1"

	result, ready := resultOf(job, 1, true, []podObject{other, attempt(1, ""), attempt(0, `{"promoted":2}`)})

	if !ready || result.report == nil || result.report.Promoted != 2 {
		t.Errorf("resultOf = %+v, ready %v, want a report of 2 promoted frames", result, ready)
	}
}

func TestPromotionPending(t *testing.T) {
	cases := []struct {
		name       string
		annotation string
		want       int32
	}{
		{"a count", "2", 2},
		{"no count", "", 0},
		{"a count that does not parse", "two", 0},
		{"a count too large for an int32", "4294967296", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := jobObject{}
			j.Metadata.Annotations = map[string]string{annotationPending: c.annotation}
			if got := promotionPending(j); got != c.want {
				t.Errorf("promotionPending = %d, want %d", got, c.want)
			}
		})
	}
}

func TestPromotionNumber(t *testing.T) {
	job := func(component, number string) jobObject {
		j := jobObject{}
		j.Metadata.Labels = map[string]string{labelComponent: component}
		j.Metadata.Annotations = map[string]string{annotationNumber: number}
		return j
	}
	cases := []struct {
		name string
		job  jobObject
		want int32
		ok   bool
	}{
		{"a promotion Job", job(componentPromotion, "3"), 3, true},
		{"another Job of the operator", job("worker", "3"), 0, false},
		{"a number that does not parse", job(componentPromotion, "three"), 0, false},
		{"a number too large for an int32", job(componentPromotion, "4294967296"), 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := promotionNumber(c.job); got != c.want || ok != c.ok {
				t.Errorf("promotionNumber = %d, %v, want %d, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

func TestAReportIsAppliedOnce(t *testing.T) {
	target := withPending(m42(), 2, 0)
	result := promotionResult{job: "m42-promote-1", number: 1, claim: "frames", pending: 2,
		report: &promote.Report{Totals: luminance(2), Promoted: 2}}

	_, first := result.apply(&target)
	after := target.Status.Sequences[0]
	_, second := result.apply(&target)

	if !first || second || target.Status.Sequences[0] != after || after.Archived != 2 || after.Pending != 0 {
		t.Errorf("apply returned %v and %v, and the sequence is %+v", first, second, target.Status.Sequences[0])
	}
}

// The Job and pod watches deliver events independently, so a Job that
// succeeded can be in the store before its pod.
func TestASucceededJobWaitsForItsPod(t *testing.T) {
	job := jobObject{}
	job.Metadata.Name = "m42-promote-1"
	if _, ready := resultOf(job, 1, true, nil); ready {
		t.Error("the result of a succeeded Job is ready with no pod, want it to wait")
	}
}

func TestTheArchiveMessageCountsFrames(t *testing.T) {
	failed := []promote.Frame{{File: "m42/a.fits", Reason: astrophotography.ReasonCopyFailed, Message: "disk full"}}
	cases := []struct {
		name   string
		report promote.Report
		want   string
	}{
		{"one moved", promote.Report{Promoted: 1}, "The promotion Job m42-promote-1 moved 1 frame to the archive"},
		{"two moved", promote.Report{Promoted: 2}, "The promotion Job m42-promote-1 moved 2 frames to the archive"},
		{"one left", promote.Report{Left: 1, Failures: failed},
			"The promotion Job m42-promote-1 left 1 frame in the outbox, and the first failure is m42/a.fits: disk full"},
		{"two left", promote.Report{Left: 2, Failures: failed},
			"The promotion Job m42-promote-1 left 2 frames in the outbox, and the first failure is m42/a.fits: disk full"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result := promotionResult{job: "m42-promote-1", report: &c.report}
			if got := result.availability().Message; got != c.want {
				t.Errorf("message %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheCompleteMessageCountsFrames(t *testing.T) {
	cases := []struct {
		name            string
		archived, count int32
		want            string
	}{
		{"none of one", 0, 1, "0 frames of 1 are in the archive"},
		{"one of one", 1, 1, "1 frame of 1 is in the archive"},
		{"two of three", 2, 3, "2 frames of 3 are in the archive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := m42()
			target.Status.Sequences = []astrophotography.SequenceProgress{{Sequence: target.Spec.Sequences[0], Archived: c.archived}}
			target.Status.Sequences[0].Count = c.count
			if got := completeness(&target).Message; got != c.want {
				t.Errorf("message %q, want %q", got, c.want)
			}
		})
	}
}
