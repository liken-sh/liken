package main

// A runner does not image a target whose altitude is at or below the
// horizon of the reservation's telescope. That horizon is the Horizon
// named by the Telescope's spec.horizon, or 0° at every azimuth when
// spec.horizon is empty. The runner checks before it claims a target and
// before each frame. Each check covers the start and the end of the next
// frame, so a target that would set during a long exposure is released
// before that frame.
//
// sky answers when a target rises and sets (skyquestions.go). The runner
// asks once for all the targets that it chooses from, and keeps the answer
// for the one that it claims, so the check before each frame needs no
// question.
//
// When no target can be imaged, the runner waits until the earliest
// rise among the targets below the horizon, or until a watched object
// changes, and then checks again.

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// skyLimit is the site and the horizon profile of a reservation's
// telescope.
type skyLimit struct {
	site sky.Site
	// known is false when the cache has no Observatory for the session.
	// Without a site no target has an altitude, so every target passes.
	known bool
	// profile is nil for a flat horizon at 0°.
	profile observatory.Profile
	// about names the horizon in the Imaging message. note explains why
	// the horizon is flat, and is empty when it is not.
	about, note string
}

// skyLimit reads the site from the session's Observatory, and the
// horizon from the Telescope's current spec.horizon. The reservation's
// session records only what the running devices depend on. The horizon
// changes no device, so an edit to it applies at the next check.
func (r *runner) skyLimit() skyLimit {
	stores := r.o.stores.collections
	site, known := informer.Cached[observatory.Observatory](stores[observatory.ObservatoryKind.Name].View(),
		r.namespace+"/"+r.res.Status.Session.Observatory)
	if !known {
		return skyLimit{}
	}
	telescopeName := r.res.Spec.Telescope
	const flat = "so the operator uses a horizon of 0° at every azimuth"
	limit := skyLimit{
		site:  sky.Site{LatitudeDegrees: site.Spec.Location.Latitude, LongitudeDegrees: site.Spec.Location.Longitude, HeightMeters: site.Spec.Location.Elevation},
		known: true,
		about: "the horizon of telescope " + telescopeName,
		note:  fmt.Sprintf("Telescope %s has no spec.horizon, %s", telescopeName, flat),
	}
	telescope, found := informer.Cached[observatory.Telescope](stores[observatory.TelescopeKind.Name].View(), r.namespace+"/"+telescopeName)
	if !found || telescope.Spec.Horizon == "" {
		return limit
	}
	name := telescope.Spec.Horizon
	horizon, found := informer.Cached[observatory.Horizon](stores[observatory.HorizonKind.Name].View(), r.namespace+"/"+name)
	if !found {
		limit.note = fmt.Sprintf("The Horizon %s that telescope %s refers to does not exist, %s", name, telescopeName, flat)
		return limit
	}
	// The CRD rejects a profile that does not parse, so this error means
	// the Horizon was created before the CRD had that rule.
	profile, err := observatory.ParseProfile(horizon.Spec.Profile)
	if err != nil {
		limit.note = fmt.Sprintf("The Horizon %s that telescope %s refers to does not parse, %s: %v", name, telescopeName, flat, err)
		return limit
	}
	limit.profile = profile
	limit.about, limit.note = fmt.Sprintf("the Horizon %s of telescope %s", name, telescopeName), ""
	return limit
}

// riseSpan is how far ahead the runner asks when a target rises and sets.
// The stars return to the same place after 23 hours and 56 minutes, so a
// target that does neither in this span never does.
const riseSpan = 24 * time.Hour

// skyPath is when a position rises and sets after asked, for one horizon.
type skyPath struct {
	limit    skyLimit
	position coordinates.Position
	asked    time.Time
	target   sky.Target
}

// covers reports whether the path answers for the position and the horizon
// at now. It does from the question until the target first sets, and at
// most for riseSpan.
func (p *skyPath) covers(l skyLimit, position coordinates.Position, now time.Time) bool {
	return p != nil && p.target.Above && p.position == position && now.Sub(p.asked) < riseSpan &&
		(p.target.Sets.IsZero() || now.Before(p.target.Sets)) && reflect.DeepEqual(p.limit, l)
}

// below is the result of a check that finds a target at or below the
// horizon. rises is when the target next rises above the horizon after it
// is below, and is zero when it does not rise within a day of the check.
type below struct {
	path *skyPath
	// at is a time when the target is below the horizon: the check, or the
	// end of the frame that would start then.
	at    time.Time
	rises time.Time
	// frame is the part of the message that gives the exposure, and is
	// empty when the target is below the horizon at the check.
	frame string
}

// check returns nil when the target is above the horizon at now, and
// stays above it until the end of its next frame if that frame starts now.
// When the frame's exposure does not parse, the target passes, and expose
// reports the parse error. A target with no path passes too (pathsOf).
func (p *skyPath) check(t *astrophotography.Target, now time.Time) *below {
	if p == nil {
		return nil
	}
	b := &below{path: p, at: now, rises: p.target.Rises}
	if !p.target.Above {
		return b
	}
	index, left := nextSequence(aligned(t))
	if !left || p.target.Sets.IsZero() {
		return nil
	}
	exposure, err := t.Spec.Sequences[index].ExposureDuration()
	if err != nil || now.Add(exposure).Before(p.target.Sets) {
		return nil
	}
	b.at, b.frame = now.Add(exposure), fmt.Sprintf(" when a frame of %s ends", exposure)
	// A target that passes behind a tree is up again when the frame ends.
	if !b.rises.IsZero() && !b.at.Before(b.rises) {
		b.at, b.frame = p.target.Sets, fmt.Sprintf(" during a frame of %s", exposure)
	}
	return b
}

// pathsOf asks sky for the paths of the targets, by their names. A target
// whose coordinates do not parse has none, so that its slew fails and
// reports the parse error. Without a site, no target has one.
func (r *runner) pathsOf(ctx context.Context, targets []*astrophotography.Target, now time.Time) (map[string]*skyPath, error) {
	paths := map[string]*skyPath{}
	limit := r.skyLimit()
	if !limit.known {
		return paths, nil
	}
	var positions []coordinates.Position
	var names []string
	for _, t := range targets {
		if position, err := targetPosition(t); err == nil {
			positions, names = append(positions, position), append(names, t.Metadata.Name)
		}
	}
	answers, err := r.risesOf(ctx, limit, now, positions)
	if err != nil {
		return nil, err
	}
	for i, answer := range answers {
		paths[names[i]] = &skyPath{limit: limit, position: positions[i], asked: now, target: answer}
	}
	return paths, nil
}

// stillUp checks the claimed target before a frame. It asks sky only when
// the answer from the claim no longer covers the target, such as after an
// edit of the coordinates or of the Horizon. So the frames of a target go
// on while sky is away.
func (r *runner) stillUp(ctx context.Context, t *astrophotography.Target) (*below, error) {
	now, limit := time.Now(), r.skyLimit()
	position, err := targetPosition(t)
	if !limit.known || err != nil {
		return nil, nil
	}
	if !r.claimed.covers(limit, position, now) {
		paths, err := r.pathsOf(ctx, []*astrophotography.Target{t}, now)
		if err != nil {
			return nil, err
		}
		r.claimed = paths[t.Metadata.Name]
	}
	return r.claimed.check(t, now), nil
}

// message says where the target is while it is below the horizon, and when
// it rises.
func (b *below) message(ctx context.Context, r *runner, t *astrophotography.Target) (string, error) {
	at, err := r.placeOf(ctx, b.path.position, b.at)
	if err != nil {
		return "", err
	}
	is, l := "is", b.path.limit
	if b.frame != "" {
		is = "will be"
	}
	message := fmt.Sprintf("%s %s at %.1f° altitude and %.1f° azimuth%s, below %s, which is at %.1f° there",
		t.Spec.Object, is, at.AltitudeDegrees, at.AzimuthDegrees, b.frame, l.about, l.profile.Altitude(at.AzimuthDegrees))
	if b.rises.IsZero() {
		message += ", and does not rise above it within a day"
	} else {
		message += ", and rises above it at " + b.rises.UTC().Format(time.RFC3339)
	}
	if l.note != "" {
		message += ". " + l.note
	}
	return message, nil
}

// markBelow sets Imaging to False with reason BelowHorizon on a target
// that no other reservation has claimed, and releases the target when
// this reservation claimed it. It skips a target whose reason is already
// BelowHorizon, so the runner writes once each time a target goes below
// the horizon, and the message keeps the altitude from that moment. It
// writes again when the message does not say yet that the next frame is
// longer than the target stays up, because a person must then shorten
// the exposure.
func (r *runner) markBelow(ctx context.Context, t *astrophotography.Target, b *below) error {
	if t.Status.Reservation == "" && b.told(t) {
		return nil
	}
	message, err := b.message(ctx, r, t)
	if err != nil {
		return err
	}
	_, err = r.o.writeTarget(t, func(fresh *astrophotography.Target, change *statusChange) bool {
		if b.told(fresh) || (fresh.Status.Reservation != "" && fresh.Status.Reservation != r.name) {
			return false
		}
		fresh.Status.Reservation, fresh.Status.Exposure = "", nil
		change.setImaging(fresh, false, astrophotography.ReasonBelowHorizon, fmt.Sprintf("Reservation %s: %s", r.name, message))
		return true
	})
	return err
}

// told reports whether the Imaging condition already gives the reason.
func (b *below) told(t *astrophotography.Target) bool {
	c, _ := conditions.Find(t.Status.Conditions, astrophotography.ConditionImaging)
	return c.Reason == astrophotography.ReasonBelowHorizon && strings.Contains(c.Message, b.frame)
}

// riseWait returns how long an idle runner waits when nothing changes:
// until the earliest rise that noteRise recorded, or forever when there
// is none.
func (r *runner) riseWait() time.Duration {
	if r.nextRise.IsZero() {
		return forever
	}
	return max(time.Until(r.nextRise), 0)
}

// noteRise records b's rise time when it is the earliest so far.
func (r *runner) noteRise(b *below) {
	if !b.rises.IsZero() && (r.nextRise.IsZero() || b.rises.Before(r.nextRise)) {
		r.nextRise = b.rises
	}
}
