package main

// A resource's spec.requires lists conditions on other resources that
// must be True before a reservation starts the resource's equipment,
// such as a person's SetUp on a portable telescope, or a
// WeatherStation's Safe so that nothing powers on in the rain.
//
// The reservation checks requirements before it starts each INDI
// server. The Wait step checks the requirements of the Observatory and
// of the devices on its server, before the reservation takes the
// telescope. The Requires step checks those of the Telescope and of the
// devices on its server, after StartSite and before PowerOn. So a
// Telescope can require the Safe of a WeatherStation on the
// Observatory's server, because the station reports Safe only after
// StartSite connects it. The same requirement on the Observatory would
// never be met.
//
// The `requires` of an activation action is not a requirement of the
// session: the action waits for it once the equipment runs. The exception is
// a SetUp that is True while the operator doesn't know its night. An
// activation could unpark the mount and then wait for that SetUp until it
// fails, and a resource's triggers don't run before its activation has ended
// well, so rain could not park the mount. The session therefore waits for sky
// before anything moves. A SetUp that is False doesn't hold up the session,
// because a person can write it at any moment.
//
// Requirements are checked only before the session starts. When a
// condition turns False while the equipment runs, a trigger in
// spec.triggers must handle it.
//
// When a step still waits at dawn, the reservation ends without
// powering on the telescope's equipment, because a session that starts
// after dawn cannot take images. The step becomes Skipped with the
// conditions it waited for in its summary. After the Requires step,
// deactivation stops what StartSite started. After the Wait step, the
// reservation is Released without taking the telescope.
//
// The operator doesn't know a dawn that sky has not answered (dawn.go). A
// step that waits then keeps waiting, also when its requirements are met,
// because the night can be over.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// gateOf returns the resources whose requirements are checked before a
// server starts: the server's owner and each device on that server.
func (t *tree) gateOf(owner resource, ref serverRef) []resource {
	resources := []resource{owner}
	for _, d := range t.devicesOn(ref) {
		resources = append(resources, t.ofDevice(d))
	}
	return resources
}

// setUpsOf returns the SetUps that the activation actions of the resources
// require and that are True. unknown are those whose night the operator
// doesn't know, and known are the others. An action whose requirement names
// nothing is left out, because it fails with a better message.
func (o *operator) setUpsOf(t *tree, resources []resource) (unknown, known []string) {
	for _, r := range resources {
		for i, a := range r.procedures.Activation {
			if !(procCall{trigger: observatory.TriggerActivation}).needsTonight(a) {
				continue
			}
			for j, req := range a.Requires {
				if req.Type != observatory.ConditionSetUp || conditionStatus(req.Status) != observatory.ConditionTrue {
					continue
				}
				targets, err := t.resolve(r, fmt.Sprintf("spec.activation[%d].requires[%d] of %s", i, j, r), req.Kind, req.Name, false)
				if err != nil {
					continue
				}
				conditions, _ := t.conditionsOf(targets[0].kind, targets[0].name)
				c := conditionOf(conditions, req.Type)
				if c.Status != observatory.ConditionTrue {
					continue
				}
				text := fmt.Sprintf("%s %s=%s", targets[0], req.Type, observatory.ConditionTrue)
				if _, nightKnown, why := o.setUpEnded(t, targets[0], c); !nightKnown {
					unknown = append(unknown, text+why)
				} else {
					known = append(known, text)
				}
			}
		}
	}
	return unknown, known
}

// unmet returns the requirements that are not met as waiting and those
// that are met as held, each as text such as "Telescope east
// SetUp=True". A requirement whose target does not exist is not met,
// and its text names the spec.requires entry so a person can find it.
func (o *operator) unmet(t *tree, resources []resource) (waiting, held []string) {
	for _, r := range resources {
		for i, req := range r.procedures.Requires {
			targets, err := t.resolve(r, fmt.Sprintf("spec.requires[%d] of %s", i, r), req.Kind, req.Name, false)
			if err != nil {
				waiting = append(waiting, err.Error())
				continue
			}
			want := conditionStatus(req.Status)
			text := fmt.Sprintf("%s %s=%s", targets[0], req.Type, want)
			conditions, _ := t.conditionsOf(targets[0].kind, targets[0].name)
			c := conditionOf(conditions, req.Type)
			ended, _, why := o.setUpEnded(t, targets[0], c)
			if c.Status != want || ended {
				waiting = append(waiting, text+why)
			} else {
				held = append(held, text)
			}
		}
	}
	return waiting, held
}

// dawnError ends the Wait or Requires step at dawn. runStep records
// the step as Skipped with the error's text.
type dawnError struct{ summary string }

func (g dawnError) Error() string { return g.summary }

// dawnPrefix starts the summary of a step that dawn ended. A reservation
// that ends for another reason, such as spec.end, also leaves Wait or
// Requires Skipped, so the prefix tells the two apart.
const dawnPrefix = "Dawn came at "

func endedAtDawn(steps []observatory.Step) bool {
	return dawnSummary(steps) != ""
}

// dawnSummary returns the summary of the step that dawn ended, or ""
// when dawn ended none.
func dawnSummary(steps []observatory.Step) string {
	for _, s := range steps {
		if (s.Name == observatory.StepWait || s.Name == observatory.StepRequires) &&
			s.State == observatory.StepSkipped && strings.HasPrefix(s.Summary, dawnPrefix) {
			return s.Summary
		}
	}
	return ""
}

// gate is the state of the requirements checked before one server
// starts.
type gate struct {
	// waiting is the step's message, or "" when every requirement is met.
	waiting string
	held    []string
	// dawn is when the wait ends. It is zero when nothing waits, when
	// the telescope's Observatory is missing, because dawn needs the
	// Observatory's location, and while sky has not said when it is.
	dawn time.Time
}

// startsAtOnce is how long after a step began a requirement can turn met
// without a look at dawn. A WeatherStation that StartSite has just
// connected takes a few seconds to report that it is Safe, and that wait is
// too short for a night to end in.
const startsAtOnce = time.Minute

// gateOn checks the requirements of the resources. waited says whether the
// step was waiting for one just before. It returns dawnError when the step
// waits or waited for a requirement and the first dawn after began, at the
// telescope's Observatory, has passed.
//
// Requirements that are met at the first look, or within startsAtOnce of
// began, start the session whatever the time of day, as they do for a
// session in daylight. So an Observatory that requires only a Safe
// WeatherStation also starts without sky.
func (o *operator) gateOn(t *tree, resources []resource, telescope *observatory.Telescope, began time.Time, waited bool) (gate, error) {
	waiting, held := o.unmet(t, resources)
	g := gate{held: held}
	unknown, known := o.setUpsOf(t, resources)
	waiting = append(waiting, without(unknown, waiting)...)
	// A step that waited for sky looks at the dawn when sky has answered,
	// because the night can be over.
	held = append(slices.Clone(held), without(known, held)...)
	if len(waiting) == 0 && (!waited || len(held) == 0 || time.Since(began) < startsAtOnce) {
		return g, nil
	}
	nightKnown, refused := true, ""
	if site, ok := t.observatories[telescope.Spec.Observatory]; ok {
		if g.dawn, nightKnown = o.nights.dawnAfter(began, site); !nightKnown {
			refused = o.nights.refusalOf(endAfter(began, site))
		}
	}
	list := strings.Join(waiting, ", ")
	switch {
	case len(waiting) > 0:
		g.waiting = "waiting for " + list
	case nightKnown:
		list = strings.Join(held, ", ")
	default:
		g.waiting = "waiting for sky to say when this night ends"
	}
	if refused != "" {
		g.waiting += ". The container sky of observatory-operator's pod refused to say when this night ends, and this reservation doesn't start until it does: " + refused
	} else if problem := o.nights.trouble(); problem != "" && !nightKnown {
		g.waiting += ". The container sky of observatory-operator's pod doesn't answer, and this reservation doesn't start until it does: " + problem
	}
	if !g.dawn.IsZero() && !time.Now().Before(g.dawn) {
		return gate{}, dawnError{fmt.Sprintf(dawnPrefix+"%s while waiting for %s, so the session did not start",
			g.dawn.UTC().Format(time.RFC3339), list)}
	}
	return g, nil
}

// without returns the texts of list that are not in others, each once.
func without(list, others []string) []string {
	var out []string
	for _, text := range list {
		if !slices.Contains(others, text) && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

// waitedForRequirement returns whether a step that an operator restart
// interrupted was waiting for a requirement, from the summary that gateOn's
// message became.
func waitedForRequirement(s *observatory.Step) bool {
	return strings.HasPrefix(s.Summary, "Waiting for ") && !strings.HasPrefix(s.Summary, waitingForReservation)
}

// requires runs the Requires step. A change to the tree wakes it, and
// its only timer is the dawn that ends the wait.
func (r *runner) requires(ctx context.Context, w *stepWork) (outcome, error) {
	step := r.step(observatory.StepRequires)
	began, waited := *step.StartTime, waitedForRequirement(step)
	for {
		if ctx.Err() != nil {
			return outcome{}, context.Cause(ctx)
		}
		wake := r.o.structure.wait()
		t := r.o.snapshot()
		telescope, ok := t.telescopes[r.res.Spec.Telescope]
		if !ok {
			return outcome{}, fmt.Errorf("spec.telescope names Telescope %s, which does not exist", r.res.Spec.Telescope)
		}
		g, err := r.o.gateOn(t, t.gateOf(ofTelescope(telescope), serverRef{observatory.TelescopeKind, telescope.Metadata.Name}), telescope, began, waited)
		switch {
		case err != nil:
			return outcome{}, err
		case g.waiting == "" && len(g.held) > 0:
			return done("found %s", strings.Join(g.held, ", "))
		case g.waiting == "":
			return skipped("no requirements on Telescope %s or its devices", telescope.Metadata.Name)
		}
		waited = true
		w.report(g.waiting)
		awaitChangeOr(ctx, wake, g.dawn)
	}
}

func asDawnError(err error) (dawnError, bool) {
	var g dawnError
	return g, errors.As(err, &g)
}
