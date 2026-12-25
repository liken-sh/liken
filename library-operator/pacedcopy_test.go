package main

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

func manyGenres(from, count int) []statement {
	statements := make([]statement, count)
	for at := range statements {
		statements[at] = writeGenre(fmt.Sprintf("movie:tmdb:%d", from+at), "Drama")
	}
	return statements
}

func TestAWalkWaitsUntilItsRowsAreSafe(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		paced := &pacedCopy{storeCopy: file}
		agent.Hold()
		wrote(t, paced, manyGenres(0, pacedEdits-1)...)
		wrote(t, paced, manyGenres(0, pacedEdits-1)...)
		done := make(chan struct{})
		go func() {
			defer close(done)
			wrote(t, paced, manyGenres(pacedEdits, 1)...)
		}()
		time.Sleep(pacedWait / 2)
		select {
		case <-done:
			t.Error("the walk went on before its rows were safe")
		default:
		}

		agent.Release()
		released := time.Now()
		<-done

		if waited := time.Since(released); waited != 0 {
			t.Errorf("the walk waited %s longer than its rows needed", waited)
		}
	})
}

func TestAWalkPausesAgainAfterAnAnswer(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		paced := &pacedCopy{storeCopy: file}
		wrote(t, paced, manyGenres(0, pacedEdits)...)
		agent.Hold()
		started := time.Now()

		wrote(t, paced, manyGenres(pacedEdits, pacedEdits)...)

		if waited := time.Since(started); waited != pacedWait {
			t.Errorf("the second pause took %s, want its limit of %s", waited, pacedWait)
		}
	})
}

func TestAWalkGoesOnWhenNoOtherMachineAnswers(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		paced := &pacedCopy{storeCopy: file}
		agent.Hold()
		started := time.Now()

		for at := range 3 {
			wrote(t, paced, manyGenres(at*pacedEdits, pacedEdits)...)
		}

		if waited := time.Since(started); waited != pacedWait {
			t.Errorf("the walk waited %s in all, want the %s of one pause", waited, pacedWait)
		}
	})
}
