# `make test` runs the same commands as CI, so a change that passes here
# passes there. The Go checks are in this Makefile, and the docs checks
# are in docs/Makefile. The coverage threshold is in .testcoverage.yml,
# which CI reads too.

# A recipe that fails can leave a half-written target that is newer
# than its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

# The crates of the workspace in Cargo.toml, which the images of the sequencers and
# the program send-clock are built from.
CRATES := bass click clock drums file-player grid midifile

.PHONY: test
test: test-go test-chord $(addprefix test-,$(CRATES)) test-docs

# A package with no test file adds nothing to the coverage profile, so
# the coverage check would pass it unmeasured. test-go fails when this
# list is not empty.
UNTESTED_PACKAGES := go list -f '{{if not (or .TestGoFiles .XTestGoFiles)}}{{.ImportPath}}{{end}}' ./...

# The tests run twice, once for the coverage and once for the race detector.
# One run can do both with -covermode=atomic, but then the race detector
# watches every counter of the coverage too. The survey of chord/ takes a
# minute that way, and 3 seconds without the counters. The answers of chord/ to
# a million sets of keys take a minute with either one, so both runs leave them
# out, and they have a third run.
#
# go-test-coverage is a `tool` dependency in go.mod, so test-go needs
# only the Go toolchain.
.PHONY: test-go
test-go:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	test -z "$$($(UNTESTED_PACKAGES))" || { echo 'packages with no test file:'; $(UNTESTED_PACKAGES); exit 1; }
	go vet ./...
	go test -coverprofile=coverage.out ./...
	go tool go-test-coverage --config=.testcoverage.yml
	go test -race -short -vet=off ./...
	go test -vet=off -run TestTheAnswersToHeldKeys ./chord

# The crate that finds and names chords, in the directory of the Go package
# with the same job.
.PHONY: test-chord
test-chord:
	$(MAKE) -C chord test

# The minimum percentage of lines that the tests of a crate cover. Raise it when
# they cover more, and don't lower it.
FLOOR_bass := 96
FLOOR_click := 95
FLOOR_clock := 92
FLOOR_drums := 91
FLOOR_file-player := 90
FLOOR_grid := 96
FLOOR_midifile := 98

# CI has a job for each crate. The run with the counters of the coverage is the only one
# of the tests. It doesn't optimize, because rustc puts small functions into their
# callers, and llvm-cov then says that nobody called them.
.PHONY: $(addprefix test-,$(CRATES))
$(addprefix test-,$(CRATES)): test-%:
	cargo fmt -p $* --check
	cargo clippy -p $* --all-targets --locked -- -D warnings
# A program that an earlier run built from other sources would count as not covered.
	cargo llvm-cov clean --workspace
	CARGO_PROFILE_DEV_OPT_LEVEL=0 cargo llvm-cov -p $* --all-targets --locked --fail-under-lines $(FLOOR_$*)
	cargo llvm-cov report -p $* --cobertura --output-path coverage-$*.xml

.PHONY: test-docs
test-docs:
# The reference pages are generated and committed. A fresh checkout
# gives every file the time of the checkout, so make could skip a page
# that a change to the generator in brand/ made stale. -B regenerates
# every page. The check fails when a page differs from the git index or
# is a new untracked file.
	$(MAKE) -C docs -B generate
	git diff --quiet -- docs/content/docs/reference \
		&& test -z "$$(git ls-files --others --exclude-standard -- docs/content/docs/reference)" \
		|| { git status --short -- docs/content/docs/reference; exit 1; }
	$(MAKE) -C docs test
# skills/ is generated from the guides and committed. The check fails
# when a guide changed and nobody ran `make -C docs skills`. It compares
# with the git index, not the last commit, so a commit that stages a
# guide together with its regenerated skill passes.
	$(MAKE) -C docs skills
	git diff --quiet -- skills && test -z "$$(git ls-files --others --exclude-standard -- skills)" \
		|| { git status --short -- skills; exit 1; }
	$(MAKE) -C docs build

# coverage-report renders the coverage of the Go programs and of each crate as one HTML
# page for the site. It reads the files that test-go and the tests of the crates wrote.
# `test` does not depend on it, so a failure to render the report fails no test.
# coverage is a tool of the docs module, so the command runs from docs/.
RUST_REPORTS := $(patsubst %,coverage-%.xml,chord $(CRATES))

.PHONY: coverage-report
coverage-report: coverage.out $(RUST_REPORTS)
	cd docs && go tool coverage \
		-title midi-operator \
		-root .. \
		-out ../coverage.html \
		-label Go $(foreach crate,chord $(CRATES),-label "Rust ($(crate))") \
		../coverage.out $(addprefix ../,$(RUST_REPORTS))

coverage.out:
	$(MAKE) test-go

coverage-%.xml:
	$(MAKE) test-$*
