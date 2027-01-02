# This Makefile names the checks a change must pass, and delegates each
# one to the domain that owns it. `make test` runs every check CI runs,
# in the same commands, so a change that passes here passes there. The
# Go operator is the module in this directory, so its checks are here;
# the media browser and the docs are their own domains with their own
# Makefiles.
#
# The coverage floors are the one number each gate enforces: the Go
# floor is in .testcoverage.yml, and the Rust floor is in
# media-browser/Makefile. CI reads the same files, so a floor moves in
# one place.
#
# CI also runs test-comparison, which is not part of `make test`, because it
# needs root.

# A recipe that fails, or a build that is killed during one, leaves its
# target partly written and newer than its inputs. make deletes that
# target, so the next build makes it again and does not take it as
# current.
.DELETE_ON_ERROR:

.PHONY: test
test: test-go test-media-browser test-nfo test-progress test-container test-programs test-volume test-workers test-docs

# One run of the tests gives both the race check and the coverage
# profile, because -race with -covermode=atomic does both.
#
# go-test-coverage is a pinned tool dependency (the `tool` directive
# in go.mod), so the gate needs nothing installed beyond the Go
# toolchain.

# The pod build is the program every pod and Job the operator creates
# runs, built with the tag pod (operate_pod.go says why). The check vets
# it and fails when anything in it links client-go, so a new import
# cannot bring client-go into every reporter pod and every library Job.
POD_BUILD_CLIENT_GO := go list -tags pod -deps . | grep '^k8s.io/client-go'

# The race detector checks every package except SQLite itself, which is C
# translated to Go and not our code. The tests make their stores with it.
RACE := -race -gcflags=github.com/ncruces/go-sqlite3-wasm/v6=-race=false

# The limit for each package. It is shorter than the limit of the job in
# package.toml, so go test can print which test hangs before CI stops the
# job. Both limits are temporary, as package.toml says.
TEST_TIMEOUT := 15m

.PHONY: test-go
test-go:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	go vet ./...
	go vet -tags pod .
	test -z "$$($(POD_BUILD_CLIENT_GO))" || { echo 'the pod build links client-go:'; $(POD_BUILD_CLIENT_GO); exit 1; }
	go test $(RACE) -timeout $(TEST_TIMEOUT) -covermode=atomic -coverprofile=coverage.out ./...
	go tool go-test-coverage --config=.testcoverage.yml

.PHONY: test-media-browser
test-media-browser:
	$(MAKE) -C media-browser test

.PHONY: test-nfo
test-nfo:
	$(MAKE) -C nfo test

.PHONY: test-progress
test-progress:
	$(MAKE) -C progress test

.PHONY: test-container
test-container:
	$(MAKE) -C container test

.PHONY: test-programs
test-programs:
	$(MAKE) -C programs test

.PHONY: test-volume
test-volume:
	$(MAKE) -C volume test

# The workers of the heavy facts, and what they share.
.PHONY: test-workers
test-workers:
	$(MAKE) -C work test
	$(MAKE) -C trickplay test
	$(MAKE) -C appearances test
	$(MAKE) -C titles test

.PHONY: test-docs
test-docs:
# The reference pages are generated and committed, so a checkout
# carries them. make decides that a page is current by comparing file
# times, and a fresh checkout gives each file the time that git wrote
# it. So in CI, make cannot be trusted to rebuild a page, and a change
# to a generator in brand/ can leave a stale page that the site
# publishes. The check runs the generate target with -B, which
# regenerates every page whatever the times say. It fails when the
# result differs from what git has staged, or adds an untracked file,
# as the skills check below does.
	$(MAKE) -C docs -B generate
	git diff --quiet -- docs/content/docs/reference \
		&& test -z "$$(git ls-files --others --exclude-standard -- docs/content/docs/reference)" \
		|| { git status --short -- docs/content/docs/reference; exit 1; }
	$(MAKE) -C docs test
# skills/ is generated from the guides and committed, so a checkout
# carries it. The check regenerates it and fails when the result differs
# from what git has staged, or adds an untracked file, which means a
# guide changed and nobody ran `make -C docs skills`. The comparison is
# with the index, not with the last commit, so a commit that stages a
# guide and its regenerated skill together passes.
	$(MAKE) -C docs skills
	git diff --quiet -- skills && test -z "$$(git ls-files --others --exclude-standard -- skills)" \
		|| { git status --short -- skills; exit 1; }
	$(MAKE) -C docs build

# The report is the coverage data as one page the site publishes at
# /coverage.html. It reads what the gates already wrote: the Go
# profile from test-go, and the Cobertura files from the targets of the
# crates. Run `make test` first, or the inputs are stale or missing.
#
# `test` does not depend on this, because a gate and a report are
# separate acts: the gate says pass or fail, and the report says
# where the lines are.
#
# The tool is the brand component's, pinned as a tool dependency of
# the docs module the way Hugo and crdref are, so it runs from docs/
# and needs nothing installed. -root names the tree the inputs
# describe, which is this directory.
COVERAGE_INPUTS := coverage.out coverage-media-browser.xml coverage-nfo.xml coverage-progress.xml \
	coverage-container.xml coverage-programs.xml \
	coverage-work.xml coverage-trickplay.xml coverage-appearances.xml coverage-titles.xml

.PHONY: coverage-report
coverage-report:
	cd docs && go tool coverage -title library-operator -root .. \
		-label Go -label "Rust (media-browser)" -label "Rust (nfo)" -label "Rust (progress)" \
		-label "Rust (container)" -label "Rust (programs)" \
		-label "Rust (work)" -label "Rust (trickplay)" \
		-label "Rust (appearances)" -label "Rust (titles)" \
		-out ../coverage.html \
		$(addprefix ../,$(COVERAGE_INPUTS))

# The comparison of two builds of the programs of a library's Jobs
# (comparison/main.go). It needs root and Linux. `make comparison` builds, and
# the other two targets only run.
#
#   make comparison
#   make compare-fact FACT=films/nfo:overview+tagline
#   make compare                              every Job, with what CANDIDATE has
#   make compare PORTED=scan,overview
#   make compare CANDIDATE=                   the reference with itself
#   make compare-everything                   every library, in up to an hour
#
# The libraries, the saved states, and the last runs are under COMPARISON, in
# a directory for each checkout. REFERENCE is the program that is right, and
# PORTED is what CANDIDATE runs: modes and facts, all, or present for those
# that it has. REFERENCE runs the other containers. What cargo builds for
# CANDIDATE is under CANDIDATE_TARGET.
COMPARISON := /work/comparison/$(notdir $(abspath ..))
REFERENCE := /work/reference/library-operator-pod-fixed-clock
CANDIDATE_TARGET := $(COMPARISON)/target
CANDIDATE = $(CANDIDATE_TARGET)/release/library-operator-programs
PORTED := present
FLAGS :=
COMPARE := $(COMPARISON)/comparison -work $(COMPARISON) -reference $(REFERENCE) -candidate '$(CANDIDATE)'

.PHONY: comparison
comparison: comparison-program $(REFERENCE) comparison-candidate

.PHONY: comparison-program
comparison-program:
	mkdir -p $(COMPARISON)
	CGO_ENABLED=0 go build -trimpath -o $(COMPARISON)/ ./comparison ./comparison/tool

# The Go program of this checkout, with the clock of the comparison. A
# reference that is there stays, because every checkout compares with one.
$(REFERENCE): | comparison-program
	mkdir -p $(@D)
	CGO_ENABLED=0 go build -trimpath -tags pod -ldflags "-s -w -X main.version=dev" \
		-overlay "$$($(COMPARISON)/comparison overlay "$$(go env GOROOT)" $(COMPARISON)/overlay)" -o $@ .

# The Rust programs, in a build that the comparison can give its clock. It
# links the C library as a shared one, and rustix calls that library and not
# the kernel, so each read of the clock and each wait goes through it
# (comparison/clock/preload/clock.c).
.PHONY: comparison-candidate
comparison-candidate:
	cd programs && RUSTFLAGS='-C target-feature=-crt-static --cfg=rustix_use_libc' \
		cargo build --release --locked --target-dir $(CANDIDATE_TARGET)

.PHONY: compare
compare:
	$(COMPARE) -ported $(PORTED) $(FLAGS)

# The large library has as many titles as a real one, so its table has the
# time and the memory of each container at real size.
.PHONY: compare-everything
compare-everything:
	@failed=; for library in "-size small" "-size small -seed 2" "-size unreadable" "-size large -second=false"; do \
		echo "== $$library"; \
		$(COMPARE) -ported $(PORTED) $$library $(FLAGS) || failed="$$failed, $$library"; \
	done; \
	[ -z "$$failed" ] || { echo "there are differences in$${failed#,}"; exit 1; }

.PHONY: compare-fact
compare-fact:
	$(COMPARE) -ported all -only $(FACT) $(FLAGS)

# What CI checks: the program of this checkout does what the recording says,
# and the recording has enough to find each fault that the comparison plants.
# The recording is of the small library, and `make record-comparison` writes it
# again after a change of what the programs do. The chroot of a program needs
# root.
RECORDING := comparison/testdata/small.json.gz
AS_ROOT := $(if $(filter 0,$(shell id -u)),,sudo)

.PHONY: test-comparison
test-comparison: comparison-program comparison-candidate
	$(AS_ROOT) $(COMPARE) -recording $(RECORDING) -plant

.PHONY: record-comparison
record-comparison: comparison-program $(REFERENCE)
	$(AS_ROOT) $(COMPARE) -recording $(RECORDING) -write
