package main

import (
	"context"
	"strings"
	"testing"
)

func TestRunPrintsTheVersion(t *testing.T) {
	var stdout, stderr strings.Builder
	if err := run(context.Background(), []string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --version: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != version {
		t.Fatalf("stdout = %q, want %q", stdout.String(), version)
	}
}

func TestRunWithNoVerbPrintsUsage(t *testing.T) {
	var stdout, stderr strings.Builder
	if err := run(context.Background(), nil, &stdout, &stderr); err != nil {
		t.Fatalf("run with no arguments: %v", err)
	}
	if !strings.Contains(stderr.String(), usageText) {
		t.Fatalf("stderr = %q, want the usage text", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want it empty", stdout.String())
	}
}

func TestRunRejectsAnUnknownVerb(t *testing.T) {
	var stdout, stderr strings.Builder
	err := run(context.Background(), []string{"frobnicate"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("run returned no error for an unknown verb")
	}
	if !strings.Contains(err.Error(), "frobnicate") {
		t.Fatalf("error is %q, want one that names the verb frobnicate", err)
	}
}

func TestRunRejectsAnUnknownFlag(t *testing.T) {
	var stdout, stderr strings.Builder
	if err := run(context.Background(), []string{"--nope"}, &stdout, &stderr); err == nil {
		t.Fatal("run returned no error for an unknown flag")
	}
}

func TestRunHelpIsNotAnError(t *testing.T) {
	var stdout, stderr strings.Builder
	if err := run(context.Background(), []string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --help: %v", err)
	}
	if !strings.Contains(stderr.String(), usageText) {
		t.Fatalf("stderr = %q, want the usage text", stderr.String())
	}
}

func TestRunDispatchesCapture(t *testing.T) {
	var stdout, stderr strings.Builder
	err := run(context.Background(), []string{"capture", "living-room", "-n", "house", "--format", "webm"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("run returned no error for capture with the format webm, want one")
	}
}

func TestArgAt(t *testing.T) {
	positional := []string{"capture", "living-room"}
	if got := argAt(positional, 1); got != "living-room" {
		t.Fatalf("argAt(1) = %q, want living-room", got)
	}
	if got := argAt(positional, 2); got != "" {
		t.Fatalf("argAt(2) = %q, want an empty string", got)
	}
}

func TestRunOffersCompletionBeforeParsingAFlag(t *testing.T) {
	var out, errOut strings.Builder
	if err := run(t.Context(), []string{"__complete", "--context", ""}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if out.String() != ":4\n" {
		t.Errorf("unexpected context suggestions %q", out.String())
	}
}

func TestRunPrintsTheBashCompletionScript(t *testing.T) {
	var out, errOut strings.Builder
	if err := run(t.Context(), []string{"completion", "bash"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "__complete") {
		t.Error("missing completion command")
	}
}
