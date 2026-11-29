package main

// Whether every durable copy of a Catalog's stores has caught up with its
// peers, as each copy's catchup container judges it, and the hold that
// verdict puts on a Library's Jobs. A Job's own agent syncs from the
// durable copies, so a Job that starts while a catalog copy refills can
// read part of the catalog.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The condition and its reasons. The reason names the store whose copy
// is behind, and the catalog comes first, because only a catalog copy
// that is behind holds a Library's Jobs.
const (
	catalogConditionCopiesCaughtUp    = "CopiesCaughtUp"
	catalogReasonCaughtUp             = "CaughtUp"
	catalogReasonCatalogCopiesBehind  = "CatalogCopiesBehind"
	catalogReasonProgressCopiesBehind = "ProgressCopiesBehind"
)

// How long a catalog copy that is behind holds a Library's Jobs, from the
// start of the spell that status.catalogBehind records. The bound is in
// the API, so a restarted operator or a new leader keeps it.
const behindCopiesHold = time.Hour

// How long the catalog copies must stay caught up before the spell ends.
// A copy that turns not ready for a reading or two and back would
// otherwise start a new spell each time, and a hold that restarts on each
// flap has no bound.
const behindFlapGrace = 10 * time.Minute

// nextCatalogBehind is the spell after this pass, from the spell the
// Catalog's status holds and whether a catalog copy is behind now. A
// progress copy starts no spell, because only the catalog copies hold a
// Library's Jobs.
func nextCatalogBehind(held *CatalogBehindStatus, behind bool, now time.Time) *CatalogBehindStatus {
	switch {
	case behind && held == nil:
		return &CatalogBehindStatus{Since: now}
	case behind:
		return &CatalogBehindStatus{Since: held.Since}
	case held == nil:
		return nil
	case held.CaughtUp.IsZero():
		return &CatalogBehindStatus{Since: held.Since, CaughtUp: now}
	case now.Sub(held.CaughtUp) >= behindFlapGrace:
		return nil
	}
	return held
}

// The copies of a store of two or more that have not caught up: each
// copy that runs catchup and whose catchup container is not ready, a copy
// that has not started included, because it starts empty and fills from
// its peers once it runs. A copy the scheduler has refused for the grace
// is left out, as the budgets leave it out, because it may never run.
func behindCopies(pods []*Pod, now time.Time) []string {
	var names []string
	for _, pod := range pods {
		if pod == nil || !runsCatchup(pod) || unplaceable(pod, now) {
			continue
		}
		if pod.Status.Phase != podRunning || !containerReady(pod.Status.ContainerStatuses, catchupContainer) {
			names = append(names, pod.Metadata.Name)
		}
	}
	return names
}

// Whether the pod's spec runs the catchup container, which every copy of
// a store of two or more does.
func runsCatchup(pod *Pod) bool {
	return slices.ContainsFunc(pod.Spec.Containers, func(container Container) bool {
		return container.Name == catchupContainer
	})
}

// The CopiesCaughtUp condition of one Catalog, from the copies of both
// stores the pass stands. The message also names the copies the budgets
// leave out, and says when the budgets are suspended.
func copiesCaughtUpCondition(catalog *NamespaceCatalog, catalogPods, progressPods []*Pod, now time.Time) Condition {
	condition := Condition{
		Type:               catalogConditionCopiesCaughtUp,
		Status:             ConditionTrue,
		ObservedGeneration: catalog.Metadata.Generation,
		Reason:             catalogReasonCaughtUp,
		Message:            "every copy has caught up with its peers",
	}
	switch catalogBehind, progressBehind := behindCopies(catalogPods, now), behindCopies(progressPods, now); {
	case len(catalogBehind) > 0:
		condition.Status, condition.Reason = ConditionFalse, catalogReasonCatalogCopiesBehind
		condition.Message = behindMessage(catalogBehind)
	case len(progressBehind) > 0:
		condition.Status, condition.Reason = ConditionFalse, catalogReasonProgressCopiesBehind
		condition.Message = behindMessage(progressBehind)
	}
	if leftOut := append(unplaceableCopies(catalogPods, now), unplaceableCopies(progressPods, now)...); len(leftOut) > 0 {
		condition.Message += fmt.Sprintf("; the disruption budgets leave out %s, which the scheduler cannot place",
			strings.Join(leftOut, ", "))
	}
	if reason, suspended := budgetsSuspended(catalog); suspended {
		condition.Message += fmt.Sprintf("; the disruption budgets are suspended by %s: %s", suspendBudgetsAnnotation, reason)
	}
	return condition
}

func behindMessage(names []string) string {
	return fmt.Sprintf("%s has not caught up with its peers", strings.Join(names, ", "))
}

// copiesCaughtUpIn reports whether the namespace's one Catalog reads every
// durable copy as caught up, which a Job created now carries in its
// environment. A read that fails, or a namespace with no single Catalog,
// reads false, so the Job takes the whole verdict.
func (o *operator) copiesCaughtUpIn(ctx context.Context, namespace string) bool {
	list, err := o.watched.readCatalogs(ctx)
	if err != nil {
		return false
	}
	var held []NamespaceCatalog
	for _, catalog := range list.Items {
		if catalog.Metadata.Namespace == namespace {
			held = append(held, catalog)
		}
	}
	if len(held) != 1 {
		return false
	}
	return slices.ContainsFunc(held[0].Status.Conditions, func(condition Condition) bool {
		return condition.Type == catalogConditionCopiesCaughtUp && condition.Status == ConditionTrue
	})
}

// The time until which a catalog copy that is behind holds a Library's
// Jobs, and whether a copy is behind at all. A hold that has ended still
// reports the copy behind, so the Job that starts posts an Event.
func catalogCopiesHold(catalog *NamespaceCatalog) (time.Time, bool) {
	if catalog == nil || catalog.Status.CatalogBehind == nil {
		return time.Time{}, false
	}
	for _, condition := range catalog.Status.Conditions {
		if condition.Type == catalogConditionCopiesCaughtUp && condition.Status == ConditionFalse &&
			condition.Reason == catalogReasonCatalogCopiesBehind {
			return catalog.Status.CatalogBehind.Since.Add(behindCopiesHold), true
		}
	}
	return time.Time{}, false
}
