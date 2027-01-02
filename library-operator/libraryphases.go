package main

// libraryphases.go is the table of the phases a library Job runs: what each
// phase fills, when a Library's sources serve it, and which phases it needs
// before its last pass. The Job builder reads the table to choose the
// containers, and the scheduler reads it to choose the phases of a Job that
// fills gaps.

import (
	"slices"
	"time"
)

// The phases by the name of their containers. The probe and the identity are
// named for their fact.
const (
	// A phase is named by its container, so kubectl lists the phases of a Job
	// in its pod.
	scanPhase                 = scannerContainer
	arrivalContainerName      = "arrival"
	nfoContainerName          = "nfo"
	artContainerName          = "art"
	trailerContainerName      = "trailer"
	marksContainerName        = "marks"
	colorContainerName        = factColor
	dialogueContainerName     = "dialogue"
	contributorsContainerName = "contributors"
	trailerFileContainerName  = "trailer-files"
)

// The phases whose run stops at a time limit, so their gap can be open still
// after a Job that ended well.
var timeLimitedPhases = map[string]bool{
	trailerFileContainerName: true,
	factProbe:                true,
	colorContainerName:       true,
	dialogueContainerName:    true,
}

// The phases volume, an emptyDir where each phase writes a mark when it ends
// and the others read it. All the phases start together, so a phase can't wait
// on the kubelet for the phase before it.
const (
	phasesVolumeName = "phases"
	phasesMountPath  = "/phases"
)

// One phase of a library Job. The name is the container's name, and every
// container of the Job knows its phase by that name.
type phaseSpec struct {
	name string
	// The facts the phase runs where the Library's sources serve them, in
	// the order the container runs them. An empty list is a phase this
	// Library does not run.
	facts func(library *Library, providers providerSet) []string
	// The phases whose rows open this phase's gap. A phase ends only after
	// each of them has ended.
	needs []string
}

// The phases, in the order the pod lists them. The order is for a person
// who reads the pod; every phase starts at the same time.
//
// A phase needs another where its gap query reads a row the other writes:
// nfo, art, and trailer ask a provider by the id identity writes, marks
// reads the id and the length the probe measures, dialogue reads the
// subtitle tracks the probe finds, contributors reads the
// people the credits fact writes, and the trailer files read the addresses
// the trailer fact writes. Every phase needs the walk, through the phases it
// needs or on its own.
//
// The facts that decode a whole video run in worker Jobs of their own and
// not here (factworkers.go).
var libraryPhases = []phaseSpec{
	{name: factProbe, needs: []string{scanPhase}, facts: always(factProbe)},
	{name: arrivalContainerName, needs: []string{scanPhase}, facts: always(factArrival)},
	{name: factIdentity, needs: []string{scanPhase}, facts: servedFact(factIdentity)},
	{name: nfoContainerName, needs: []string{factIdentity}, facts: servedNFOFacts},
	{name: artContainerName, needs: []string{factIdentity}, facts: servedArtFacts},
	{name: trailerContainerName, needs: []string{factIdentity}, facts: servedFact(factTrailer)},
	{name: marksContainerName, needs: []string{factIdentity, factProbe}, facts: servedFact(factMarks)},
	{name: colorContainerName, needs: []string{scanPhase}, facts: colorFacts},
	{name: dialogueContainerName, needs: []string{factProbe}, facts: dialogueFacts},
	{name: contributorsContainerName, needs: []string{nfoContainerName}, facts: servedContributorFacts},
	{name: trailerFileContainerName, needs: []string{trailerContainerName}, facts: trailerFileFacts},
}

// A phase that asks no provider, which every Library runs.
func always(fact string) func(*Library, providerSet) []string {
	return func(*Library, providerSet) []string { return []string{fact} }
}

// The color block of the spec, on unless the owner turns it off, because the
// fact asks no provider and reads a few megabytes of each film once.
type LibraryColor struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (c LibraryColor) runs() bool { return c.Enabled == nil || *c.Enabled }

// The color of the films, in a library of movies that does not turn it off.
func colorFacts(library *Library, _ providerSet) []string {
	if library.Spec.Kind != libraryKindMovies || !library.Spec.Color.runs() {
		return nil
	}
	return []string{factColor}
}

// The text of the videos, where the Library does not turn it off.
func dialogueFacts(library *Library, _ providerSet) []string {
	if !library.Spec.Dialogue.runs() {
		return nil
	}
	return []string{factDialogue}
}

// A phase of one fact, which runs where a Ready source of the Library serves
// the fact.
func servedFact(fact string) func(*Library, providerSet) []string {
	return func(library *Library, providers providerSet) []string {
		if providers.serving(library.Metadata.Namespace, library.Spec.Sources, fact) == nil {
			return nil
		}
		return []string{fact}
	}
}

// The trailer files, where the Library turns them on and a Ready source
// names a site the fact downloads from. A gap with no site to fetch from
// stands no phase, the rule every provider fact follows.
func trailerFileFacts(library *Library, providers providerSet) []string {
	if !library.Spec.Trailers.Enabled || !trailersFetchable(library, providers) {
		return nil
	}
	return []string{factTrailerFile}
}

// The blocks of the sites that the trailer-files phase downloads a trailer
// from. A Library's sources have to name one of them before the phase can pull
// anything.
var trailerFetchBlocks = []string{providerBlockArchive, providerBlockPeerTube}

// Whether any Ready source of this Library names one of trailerFetchBlocks.
// LIBRARY_SOURCES carries those blocks into the container.
func trailersFetchable(library *Library, providers providerSet) bool {
	return slices.ContainsFunc(sourceBlocks(library, providers), func(block string) bool {
		return slices.Contains(trailerFetchBlocks, block)
	})
}

// One phase a Job includes: its spec and the facts it runs for this Library.
type servedPhase struct {
	phaseSpec
	served []string
}

// The phases the Library's sources serve, in the table's order.
func servedPhases(library *Library, providers providerSet) []servedPhase {
	var phases []servedPhase
	for _, phase := range libraryPhases {
		if facts := phase.facts(library, providers); len(facts) > 0 {
			phases = append(phases, servedPhase{phaseSpec: phase, served: facts})
		}
	}
	return phases
}

// Every phase one phase waits for, through the whole table, so a phase
// whose direct need is absent from the Job still waits for what that need
// waited for. Only the phases the Job includes are kept, because a phase
// the Job leaves out never writes a mark.
func phaseNeedsOf(name string, included []string) []string {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(phase string) {
		for _, spec := range libraryPhases {
			if spec.name != phase {
				continue
			}
			for _, need := range spec.needs {
				if !seen[need] {
					seen[need] = true
					walk(need)
				}
			}
		}
	}
	walk(name)
	var needs []string
	for _, phase := range included {
		if seen[phase] {
			needs = append(needs, phase)
		}
	}
	return needs
}

// Whether one phase has work in the last report: a fact whose gap the
// reporter counted, whose refresh time has titles left to ask about, whose
// IMDb ratings are old enough to read again, or whose daily ask has come due.
// The reporter reads no Library, so scheduledGap takes out the gap's episodes
// where no container of this Library asks for them.
func phaseGapOpen(library *Library, report *libraryReport, providers providerSet,
	facts []string, now time.Time) bool {
	return slices.ContainsFunc(phaseGapNames(facts), func(gap string) bool {
		return scheduledGap(library, report, providers, gap) > 0 || refreshHasWork(library, report, gap) ||
			datasetRefreshHasWork(library, report, providers, gap, now) ||
			deathsAskHasWork(library, report, providers, gap, now)
	})
}
