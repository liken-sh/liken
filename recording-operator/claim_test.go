package main

import (
	"fmt"
	"strings"
	"testing"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/dynamic-resource-allocation/cel"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// The scheduler's library evaluates the claim's second selector here. It
// fails an allocation when the expression fails on any device of the
// class, so a device without the attribute must not be an error.
func TestTheSecondSelectorMatchesOnlyTheSource(t *testing.T) {
	t.Parallel()
	r := tuesdayPractice()
	room := practiceRoom(func(s *studio.Studio) { s.Metadata.Generation = 1 })
	taken, wait := (&cluster{
		studios: map[string]studio.Studio{namespace + "/" + studioName: room},
		sources: map[string]audioSource{sourceName: readySource()},
	}).takeSnapshot(&r)
	if wait != nil {
		t.Fatalf("the session waits: %+v", wait)
	}
	r.Status.Snapshot = taken
	selectors := newClaim(&r).Spec.Devices.Requests[0].Exactly.Selectors
	expression := selectors[len(selectors)-1].CEL.Expression
	compiled := cel.GetCompiler(cel.Features{}).CompileCELExpression(expression, cel.Options{})
	if compiled.Error != nil {
		t.Fatalf("compiling %s: %v", expression, compiled.Error)
	}
	cases := []struct {
		name       string
		attributes map[resourceapi.QualifiedName]resourceapi.DeviceAttribute
		want       bool
	}{
		{"the Source", map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{"source": {StringValue: new(sourceName)}}, true},
		{"another Source", map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{"source": {StringValue: new(sourceName + "-2")}}, false},
		{"a Sink", map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{"sink": {StringValue: new(sourceName)}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _, err := compiled.DeviceMatches(t.Context(), cel.Device{Driver: audioDriver, Attributes: c.attributes})
			if err != nil || got != c.want {
				t.Errorf("got %v and the error %v, want %v", got, err, c.want)
			}
		})
	}
}

// A name can be cut at a dot or a dash, and a part of a DNS name can't end
// with one.
func TestAChildOfALongNameHasAValidName(t *testing.T) {
	t.Parallel()
	for _, first := range []string{strings.Repeat("a", 40), strings.Repeat("a", 44), strings.Repeat("a", 45), strings.Repeat("a", 46), strings.Repeat("a", 44) + "-c"} {
		for _, suffix := range []string{componentRecorder, claimSuffix, commandArchive, commandDiscard} {
			t.Run(fmt.Sprint(len(first), suffix), func(t *testing.T) {
				r := tuesdayPractice(func(r *recording.Recording) { r.Metadata.Name = first + "." + strings.Repeat("b", 40) })
				if errs := validation.IsDNS1123Subdomain(childName(&r, suffix)); len(errs) > 0 {
					t.Errorf("%s isn't a valid name: %v", childName(&r, suffix), errs)
				}
			})
		}
	}
}
