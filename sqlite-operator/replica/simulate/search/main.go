// The search program looks for a history that breaks a property of the
// replication. It prints the shrunk history of the first failure.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"runtime/debug"
	"runtime/pprof"
	"slices"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

func main() {
	from := flag.Uint64("from", 0, "the first seed")
	count := flag.Uint64("n", 100_000, "how many histories to run")
	steps := flag.Int("steps", 150, "how many steps each history has")
	workers := flag.Int("workers", 4, "how many histories run at the same time")
	quiet := flag.Bool("quiet", false, "print only the result, as JSON, and end when the standard input closes, for the planted bugs")
	save := flag.String("save", "", "write the shrunk history of a failure to this file")
	replay := flag.String("replay", "", "run the history in this file and print each step")
	without := flag.String("without", "", "leave out a reason of the oracle, such as \"early-ack: forked\"")
	profile := flag.String("profile", "", "write a CPU profile to this file")
	flag.Parse()

	if *profile != "" {
		f, err := os.Create(*profile)
		if err != nil {
			log.Fatal(err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}

	if *quiet {
		go func() {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(1)
		}()
	}
	if *replay != "" {
		replayFile(*replay, *quiet, *without)
		return
	}
	debug.SetGCPercent(800) // the histories are small, and most of the work is allocation
	began := time.Now()
	r := simulate.Search(simulate.Seeds{From: *from, Count: *count, Steps: *steps, Workers: *workers, Without: *without}, simulate.NewMemory)
	if *quiet {
		if r.Failure != "" && *save != "" {
			small := simulate.ShrinkWithout(*without, simulate.Generate(r.Seed, *steps), simulate.NewMemory)
			if err := simulate.Save(*save, small); err != nil {
				log.Fatal(err)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			log.Fatal(err)
		}
		return
	}
	seconds := time.Since(began).Seconds()
	fmt.Printf("%d histories of %d steps in %.1f s, %.0f each second\n", r.Histories, *steps, seconds, float64(r.Histories)/seconds)
	for _, name := range slices.Sorted(maps.Keys(r.Stats)) {
		fmt.Printf("  %-34s %d\n", name, r.Stats[name])
	}
	if r.Failure == "" {
		return
	}
	fmt.Printf("seed %d failed: %s\n", r.Seed, r.Failure)
	small := simulate.ShrinkWithout(*without, simulate.Generate(r.Seed, *steps), simulate.NewMemory)
	w := simulate.RunWithout(*without, small, simulate.NewMemory, func(format string, args ...any) { fmt.Printf(format+"\n", args...) })
	fmt.Printf("%d steps: %s\n", len(small), w.Failure)
	if *save != "" {
		if err := simulate.Save(*save, small); err != nil {
			log.Fatal(err)
		}
	}
	os.Exit(1)
}

func replayFile(path string, quiet bool, without string) {
	history, err := simulate.Load(path)
	if err != nil {
		log.Fatal(err)
	}
	if quiet {
		w := simulate.RunWithout(without, history, simulate.NewMemory, nil)
		if err := json.NewEncoder(os.Stdout).Encode(simulate.Found{Histories: 1, Failure: w.Failure, Stats: w.Stats}); err != nil {
			log.Fatal(err)
		}
		return
	}
	w := simulate.RunWithout(without, history, simulate.NewMemory, func(format string, args ...any) { fmt.Printf(format+"\n", args...) })
	if w.Failure != "" {
		fmt.Println(w.Failure)
		os.Exit(1)
	}
	fmt.Println("every property holds")
}
