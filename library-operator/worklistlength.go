package main

// worklistlength.go is how many videos of a heavy fact's gap one list takes.
// The gap is newest arrival first (workgap.go), so a list takes the newest
// videos of the gap. A Library sets videosPerJob on a fact's block where one
// worker Job of the whole gap would run past its deadline. Then each list
// holds that many videos, and the list of a later library Job starts the next
// worker on the rest. The limit applies where the close container publishes
// the list, because the list's count is the worker Job's completions, and a
// worker that took a shorter share of a longer list would leave retained
// messages that no index reads.

import (
	"strconv"
	"strings"
)

// The variable that names each heavy fact's videosPerJob, as fact=count
// pairs separated by commas. A fact the Library sets no limit for has no
// pair. The container holds no API credential, so the environment is where
// it reads the Library's field.
const libraryWorkListLengthsVariable = "LIBRARY_WORK_LIST_LENGTHS"

// The value of the variable for one Library, and empty where it limits no
// fact it runs.
func workListLengths(library *Library) string {
	var pairs []string
	for _, worker := range factWorkers {
		if length := worker.videosPerJob(library); worker.enabled(library) && length > 0 {
			pairs = append(pairs, worker.fact+"="+strconv.Itoa(length))
		}
	}
	return strings.Join(pairs, ",")
}

// The lengths the variable names. A pair the container cannot read limits
// nothing, so its fact's list takes the gap as a Library with no limit does.
func parseWorkListLengths(raw string) map[string]int {
	lengths := map[string]int{}
	for _, pair := range commaNames(raw) {
		fact, value, _ := strings.Cut(pair, "=")
		if length, err := strconv.Atoi(value); err == nil && length > 0 {
			lengths[fact] = length
		}
	}
	return lengths
}

// The videos of a gap, newest arrival first (workgap.go), that one list
// takes: the first perJob of them, or the first maxWorkListLength where the
// Library sets no limit.
func listedItems(gap []workItem, perJob int) []workItem {
	length := maxWorkListLength
	if perJob > 0 {
		length = min(perJob, maxWorkListLength)
	}
	return gap[:min(len(gap), length)]
}
