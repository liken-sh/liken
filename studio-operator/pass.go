package main

// A pass brings the status of every Mixer and Studio up to date with the
// cluster and with what the drivers have read. It reads everything that
// it needs from the stores of the watches, so a pass that changes
// nothing sends no request.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// component is the source of each Event.
const component = "studio-operator"

type operator struct {
	client *apiclient.Client
	dial   dialFunc
	// recorder posts the Events. When nil, none are posted.
	recorder *events.Recorder
	metrics  *metrics
	// passes logs a pass that fails.
	passes *failurelog.Log

	watched   watched
	studios   *memo.Versions
	mixers    *memo.Versions
	selectors *selectors
	units     *mixerUnits
	commands  *muteCommands
}

func newOperator(client *apiclient.Client, dial dialFunc, recorder *events.Recorder, m *metrics) *operator {
	return &operator{
		client: client, dial: dial, recorder: recorder, metrics: m,
		studios: memo.New(), mixers: memo.New(), selectors: newSelectors(),
		passes: failurelog.Lines("studio-operator", failurelog.To(os.Stderr)),
	}
}

func (o *operator) pass(ctx context.Context) error {
	mixers, err := informer.List[studio.Mixer](o.client, whole(o.watched.mixers, o.mixers), studio.MixersPath, studio.MixerPath)
	if err != nil {
		return fmt.Errorf("listing the Mixers: %w", err)
	}
	studios, err := informer.List[studio.Studio](o.client, whole(o.watched.studios, o.studios), studio.StudiosPath, memo.NamespacedPath(studio.StudioPath))
	if err != nil {
		return fmt.Errorf("listing the Studios: %w", err)
	}
	sources := o.watched.sources.View()
	find := newFinder(o.selectors,
		informer.CachedList[resourceapi.ResourceSlice](o.watched.slices.View()),
		informer.CachedList[resourceapi.DeviceClass](o.watched.classes.View()),
		informer.CachedList[audioSource](sources), sources.Absent)
	find.midi = o.watched.midi()
	defer o.selectors.forgetUnused()

	owned := connectionOwners(mixers)
	o.units.follow(ctx, mixers, owned)
	var problems []error
	byName := map[string]*studio.Mixer{}
	for index := range mixers {
		if ctx.Err() != nil {
			return errors.Join(problems...)
		}
		item := &mixers[index]
		start := time.Now()
		err := o.settleMixer(ctx, item, owned, find)
		o.metrics.settled(studio.MixerKind, start, err)
		if err != nil {
			problems = append(problems, fmt.Errorf("writing the status of the Mixer %s: %w", item.Metadata.Name, err))
		}
		byName[item.Metadata.Name] = item
	}
	for index := range studios {
		if ctx.Err() != nil {
			return errors.Join(problems...)
		}
		item := &studios[index]
		start := time.Now()
		err := o.settleStudio(ctx, item, byName, find)
		o.metrics.settled(studio.StudioKind, start, err)
		if err != nil {
			problems = append(problems, fmt.Errorf("writing the status of the Studio %s/%s: %w", item.Metadata.Namespace, item.Metadata.Name, err))
		}
	}
	o.metrics.states.replace(mixers, studios)
	return errors.Join(problems...)
}

// whole pairs the store of a watch that has no selector with the memo of
// the operator's own writes.
func whole(collection *informer.Collection, versions *memo.Versions) informer.Held {
	view := collection.View()
	view.Whole = true
	return informer.Held{View: view, Versions: versions}
}

func (o *operator) settleMixer(ctx context.Context, item *studio.Mixer, owned owners, find *finder) error {
	var posts []conditions.Condition
	written, err := informer.SettleStatus[studio.Mixer](o.client, o.mixers, studio.MixerPath(item.Metadata.Name), item, func(held *studio.Mixer) bool {
		// After a conflict, held is a newer copy whose address can differ
		// from the one that this pass started the driver for. So look up
		// the state for the address of each copy.
		state := o.units.state(held.Metadata.Name, held.Spec.Address())
		next, wanted := composeMixerStatus(held, state, owned.owner(held.Spec), find.find(ctx, held.Spec.Source))
		next.Results = o.commands.results(held)
		next.Conditions, posts = setConditions(held.Status.Conditions, wanted, held.Metadata.Generation)
		if reflect.DeepEqual(held.Status, next) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = studio.APIVersion, studio.MixerKind, next
		return true
	})
	return o.settled(written, err, reference(studio.MixerKind, item.Metadata), posts)
}

func (o *operator) settleStudio(ctx context.Context, item *studio.Studio, mixers map[string]*studio.Mixer, find *finder) error {
	path := studio.StudioPath(item.Metadata.Namespace, item.Metadata.Name)
	var posts []conditions.Condition
	written, err := informer.SettleStatus[studio.Studio](o.client, o.studios, path, item, func(held *studio.Studio) bool {
		next, wanted := composeStudioStatus(ctx, held.Spec, mixers, find)
		if len(find.midi.unread) > 0 && !find.midi.kindMissing {
			// A recorder claims the ports in the status, so keep the ones
			// that were found last. Otherwise each restart of the operator
			// would take them away for a moment.
			last, _ := conditions.Find(held.Status.Conditions, studio.ConditionInstrumentsReady)
			if last.ObservedGeneration == held.Metadata.Generation {
				next.Instruments = held.Status.Instruments
			}
		}
		next.Conditions, posts = setConditions(held.Status.Conditions, wanted, held.Metadata.Generation)
		// A condition about a part that the spec no longer has would say
		// something about nothing.
		gone := map[string]bool{
			studio.ConditionInstrumentsReady:   len(held.Spec.Instruments) == 0,
			studio.ConditionPlaybackReady:      len(held.Spec.Playback) == 0,
			studio.ConditionBackingTracksReady: len(held.Spec.BackingTracks) == 0,
		}
		next.Conditions = slices.DeleteFunc(next.Conditions, func(c conditions.Condition) bool { return gone[c.Type] })
		if reflect.DeepEqual(held.Status, next) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = studio.APIVersion, studio.StudioKind, next
		return true
	})
	return o.settled(written, err, reference(studio.StudioKind, item.Metadata), posts)
}

// setConditions returns the held conditions with the wanted ones set,
// and the wanted ones that transitioned.
func setConditions(held, wanted []conditions.Condition, generation int64) (next, transitioned []conditions.Condition) {
	next = slices.Clone(held)
	for _, condition := range wanted {
		condition.ObservedGeneration = generation
		condition.Message = cut(condition.Message, maxMessage)
		condition.LastTransitionTime = time.Now().UTC().Truncate(time.Second)
		if conditions.Set(&next, condition) {
			transitioned = append(transitioned, condition)
		}
	}
	return next, transitioned
}

// maxMessage is the maxLength of a condition's message in the CRDs. The
// API server refuses a whole status write for one that is longer. It
// counts characters, and cut counts bytes, which are never fewer.
const maxMessage = 32768

// cut returns the start of text, at most limit bytes long, and ends it
// with "..." when it is shortened. It never splits a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit - len("...")
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "..."
}

// settled posts the Events of a write after the API server accepted it.
// The pass after a refused write finds the same transitions again. An
// object that was deleted during the pass is not an error.
func (o *operator) settled(written bool, err error, about events.ObjectReference, transitions []conditions.Condition) error {
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if written {
		for _, transition := range transitions {
			o.recorder.Transition(about, transition, conditions.False)
		}
	}
	return err
}

func reference(kind string, meta studio.Metadata) events.ObjectReference {
	return events.ObjectReference{APIVersion: studio.APIVersion, Kind: kind, Namespace: meta.Namespace, Name: meta.Name, UID: meta.UID}
}
