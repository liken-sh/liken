package main

// worklistlength.go is how many videos of a heavy fact's gap one list takes.
// The gap is newest arrival first, so a list takes the newest videos of the
// gap. A Library sets videosPerJob on a fact's block where one worker Job of
// the whole gap would run past its deadline. Then each list holds that many
// videos, and the list of a later library Job starts the next worker on the
// rest. The limit applies where the close container publishes the list,
// because the list's count is the worker Job's completions, and a worker that
// took a shorter share of a longer list would leave retained messages that no
// index reads.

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
