package main

// How long a move waits for its driver's first answer.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
)

// sentChange is a change that moves a device to a member, and was is the
// position that the device reported before it. answerBy is when the run
// that waits for the driver's answer gives up.
type sentChange struct {
	client   *indi.Client
	sent     indi.Sent
	to       string
	was      []string
	answerBy time.Time
}

// answered waits until the driver answers the change, and returns false
// when it did not answer by answerBy. An action can have a timeout of hours,
// for a slow roof or because it waits for a condition. A driver that hangs
// would hold the action that long, and a dome that must close waits for a
// mount that unparks. A driver answers a move with Busy as soon as it
// starts, so only the answer has this limit, and the move has the action's
// whole timeout.
func (s *sentChange) answered(ctx context.Context) bool {
	limited, cancel := context.WithDeadline(ctx, s.answerBy)
	defer cancel()
	_ = s.client.Replied(limited, s.sent)
	_, waiting := s.client.Unanswered(s.sent)
	return ctx.Err() != nil || !waiting
}

// settle waits for the driver's answer, and then for the end of the move.
// It returns errNoAnswer when the answer did not come in time.
func (s *sentChange) settle(ctx context.Context) error {
	if !s.answered(ctx) {
		return errNoAnswer
	}
	_, err := s.client.Settle(ctx, s.sent)
	return err
}

var errNoAnswer = errors.New("no answer")

const neverAnswered = ", and its driver never answered, so the move did not start"

// noAnswer is the error of a move whose driver did not answer the change by
// answerBy. It is no stoppedShort, even when the answer comes right after.
func noAnswer(h handle, target switchTarget) error {
	return fmt.Errorf("%s did not report that it was %s after %s%s", h, target.found, duration(interruptedWait), neverAnswered)
}
