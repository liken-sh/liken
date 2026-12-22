package main

// The operator asks sky, a sidecar of its pod, where a target is and when
// it rises (celestial/sky). While sky gives no answer, no target is
// claimed and the mount does not slew. Each eligible target says so in its
// Imaging condition, and the runner tries again after retryWait. A frame
// that is exposing goes on, because the runner asks nothing during one.

import (
	"context"
	"errors"
	"fmt"
	"time"

	sky "github.com/liken-sh/liken/celestial/sky/client"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	"github.com/liken-sh/liken/kubernetes/conditions"
)

// skySocket is where sky listens. deploy/operator.yaml mounts its
// directory into both containers.
const skySocket = "/run/sky/sky.sock"

const (
	// skyTimeout limits one try of a question. sky can compute for a few
	// seconds on the largest one, a rise of a thousand targets.
	skyTimeout = 15 * time.Second
	// skyGrace is how long a question is tried again when sky gives no
	// answer. The kubelet restarts a container that exits within seconds,
	// and such a restart should not release a target.
	skyGrace = 10 * time.Second
	// mostPositions is the most targets that one rise question may have.
	mostPositions = 1000
)

// skyError is an error of sky. It says nothing about the target, so it
// never becomes a failure of the target in status.failed.
type skyError struct{ err error }

func (e skyError) Error() string { return e.err.Error() }
func (e skyError) Unwrap() error { return e.err }

func isSkyError(err error) bool {
	var s skyError
	return errors.As(err, &s)
}

// askSky asks one question, and tries again for skyGrace while sky gives
// no answer. Its error is a skyError, except when ctx ended.
func askSky[Q, A any](ctx context.Context, ask func(context.Context, Q) (A, error), question Q) (A, error) {
	began, pause := time.Now(), time.Second
	for {
		try, cancel := context.WithTimeout(ctx, skyTimeout)
		answer, err := ask(try, question)
		cancel()
		switch {
		case err == nil:
			return answer, nil
		case ctx.Err() != nil:
			return answer, ctx.Err()
		case !errors.Is(err, sky.ErrNoAnswer) || time.Since(began)+pause > skyGrace:
			return answer, skyError{err}
		}
		if !sleep(ctx, pause, nil) {
			return answer, ctx.Err()
		}
		pause *= 2
	}
}

func skyPosition(p coordinates.Position) sky.Position {
	return sky.Position{RADegrees: p.RA, DecDegrees: p.Dec}
}

// placeOf returns where a J2000 position is at a time, seen from the
// session's site.
func (r *runner) placeOf(ctx context.Context, p coordinates.Position, at time.Time) (sky.Place, error) {
	answer, err := askSky(ctx, r.o.sky.Position, sky.PositionQuestion{Time: at, Site: r.skyLimit().site, Position: skyPosition(p)})
	return answer.Place, err
}

// risesOf returns when each position next rises and sets against the
// limit's horizon, in the order of the positions.
func (r *runner) risesOf(ctx context.Context, l skyLimit, now time.Time, positions []coordinates.Position) ([]sky.Target, error) {
	var out []sky.Target
	for start := 0; start < len(positions); start += mostPositions {
		question := sky.RiseQuestion{Time: now, Site: l.site, SpanHours: riseSpan.Hours()}
		for _, point := range l.profile {
			question.Horizon = append(question.Horizon, sky.HorizonPoint{AzimuthDegrees: point.Azimuth, AltitudeDegrees: point.Altitude})
		}
		for _, p := range positions[start:min(start+mostPositions, len(positions))] {
			question.Positions = append(question.Positions, skyPosition(p))
		}
		answer, err := askSky(ctx, r.o.sky.Rise, question)
		if err != nil {
			return nil, err
		}
		out = append(out, answer.Targets...)
	}
	return out, nil
}

func waitsForSky(t *astrophotography.Target) bool {
	c, _ := conditions.Find(t.Status.Conditions, astrophotography.ConditionImaging)
	return c.Reason == astrophotography.ReasonSkyNoAnswer
}

// markNoSky sets Imaging to False with the reason SkyNoAnswer on a target
// that no other reservation has claimed, and releases the target when this
// reservation claimed it. It writes once for each outage, because the text
// of the error can differ from try to try.
func (r *runner) markNoSky(t *astrophotography.Target, cause error) error {
	_, err := r.o.writeTarget(t, func(fresh *astrophotography.Target, change *statusChange) bool {
		if (waitsForSky(fresh) && fresh.Status.Reservation == "") || (fresh.Status.Reservation != "" && fresh.Status.Reservation != r.name) {
			return false
		}
		fresh.Status.Reservation, fresh.Status.Exposure = "", nil
		change.setImaging(fresh, false, astrophotography.ReasonSkyNoAnswer,
			fmt.Sprintf("Reservation %s doesn't slew to %s, because the container sky of astrophotography-operator's pod doesn't answer where it is. The operator asks again every %s: %v",
				r.name, t.Spec.Object, retryWait, cause))
		return true
	})
	return err
}

// markSkyAnswers replaces SkyNoAnswer on a target that this reservation
// images later. Nothing else would write its Imaging condition until its
// turn comes.
func (r *runner) markSkyAnswers(t *astrophotography.Target) error {
	if !waitsForSky(t) {
		return nil
	}
	_, err := r.o.writeTarget(t, func(fresh *astrophotography.Target, change *statusChange) bool {
		if !waitsForSky(fresh) || fresh.Status.Reservation != "" {
			return false
		}
		change.setImaging(fresh, false, astrophotography.ReasonWaiting,
			fmt.Sprintf("The target waits while reservation %s images another one", r.name))
		return true
	})
	return err
}
