# `make test` runs the same commands as CI, so a change that passes here
# passes there. The Go checks are in this Makefile, and the docs checks
# are in docs/Makefile. The coverage threshold is in .testcoverage.yml,
# which CI reads too.

# A recipe that fails can leave a half-written target that is newer
# than its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test
test: test-go test-docs manifest-check

# A package with no test file adds nothing to the coverage profile, so
# the coverage check would pass it unmeasured. test-go-lint fails when
# this list is not empty. It leaves out two packages: the program that
# searches for histories, which the tests of replica/simulate build and
# run, and storetest, the store that the tests of other packages use.
UNTESTED_PACKAGES := go list -f '{{if not (or .TestGoFiles .XTestGoFiles)}}{{.ImportPath}}{{end}}' ./... \
	| grep -vE '/(replica/simulate/search|store/storetest)$$'

# The same steps as the jobs of CI, with the two shards one after the
# other. Each test runs once, except those of store/ that also run with the
# race detector.
.PHONY: test-go
test-go: test-go-lint
	rm -rf coverage-shards
	for shard in 1 2; do \
		$(MAKE) test-go-shard SHARD=$$shard && \
		mkdir -p coverage-shards/$$shard && \
		mv coverage.out coverage-shards/$$shard/ || exit 1; \
	done
	$(MAKE) test-go-gate

.PHONY: test-go-lint
test-go-lint:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	test -z "$$($(UNTESTED_PACKAGES))" || { echo 'packages with no test file:'; $(UNTESTED_PACKAGES); exit 1; }
	go vet ./...

# CI runs the two shards side by side. Shard 1 has the replication logic
# and the store, and shard 2 has every other package. A new package is in
# shard 2 unless this pattern names it. test-go-lint vets every package,
# so the shards do not vet again.
CORE_PACKAGES := '/(replica|store|sqlite)(/|$$)'

# The race detector checks every package except SQLite itself, which is C
# translated to Go and not our code. With the detector on it, the tests of
# store/ take nearly four times as long.
#
# All tests of store/ run once without the detector, and those with several
# goroutines run a second time with it. In a test with one goroutine it finds
# nothing, except in state that two tests share, and it makes the test several
# times slower. Such a test calls oneGoroutine. Before a release, `make
# deep-race` checks that call, and looks for a race between those tests. The
# files have small pages in the second run, so a push covers those too.
RACE := -race -gcflags=github.com/ncruces/go-sqlite3-wasm/v6=-race=false
SHARD ?= 1

# The limit for each package. It is shorter than the limit of the job in
# package.toml, so go test can print which test hangs before CI stops the
# job. Both limits are temporary. The AGENTS.md at the root of the
# repository asks for fast tests, and the limits come down when the tests do.
TEST_TIMEOUT := 15m

SHARD_FLAGS := -vet=off -timeout $(TEST_TIMEOUT) -covermode=atomic

# The three parts of shard 1 run beside each other, because the tests of
# replica/ use one CPU for each package. With no package in its list, go test
# would test the current directory, so an empty list stops the target.
.PHONY: test-go-shard
test-go-shard:
ifeq ($(SHARD),1)
	$(MAKE) -j3 --output-sync=target test-go-core test-go-store test-go-store-race
	tail -n +2 coverage-store.out >>coverage.out
else
	packages=$$(go list ./... | grep -vE $(CORE_PACKAGES)) && \
		go test $(RACE) $(SHARD_FLAGS) -coverprofile=coverage.out $$packages
endif

.PHONY: test-go-core test-go-store test-go-store-race
test-go-core:
	packages=$$(go list ./... | grep -E $(CORE_PACKAGES) | grep -v '/store$$') && \
		go test $(RACE) $(SHARD_FLAGS) -coverprofile=coverage.out $$packages

test-go-store:
	go test $(SHARD_FLAGS) -coverprofile=coverage-store.out ./store

test-go-store-race:
	go test $(RACE) -tags smallpages -vet=off -timeout $(TEST_TIMEOUT) ./store -several.goroutines

# CI's gate job downloads each shard's profile into
# coverage-shards/<artifact>/coverage.out. This target sums the count
# of each block over the shards into coverage.out and checks the sum
# against the floor. go-test-coverage is a tool dependency in go.mod, so
# the gate needs nothing installed beyond the Go toolchain.
.PHONY: test-go-gate
test-go-gate:
	awk 'FNR == 1 { next } { key = $$1 " " $$2; if (!(key in count)) order[++n] = key; count[key] += $$3 } \
		END { print "mode: atomic"; for (i = 1; i <= n; i++) print order[i], count[order[i]] }' \
		coverage-shards/*/coverage.out >coverage.out
	go tool go-test-coverage --config=.testcoverage.yml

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

# coverage-report renders the coverage profile as an HTML page for the
# site. `test` does not depend on it, so a failure to render the report
# fails no test. coverage is a tool of the docs module, so the command
# runs from docs/.
.PHONY: coverage-report
coverage-report: coverage.out
	cd docs && go tool coverage \
		-title sqlite-operator \
		-root .. \
		-out ../coverage.html \
		-label Go ../coverage.out

coverage.out:
	$(MAKE) test-go

# The base builds alone, as on a cluster with no Prometheus, and then
# with the monitoring component, as on a cluster with the
# prometheus-operator.
.PHONY: manifest-check
manifest-check:
	kubectl kustomize deploy/ > /dev/null
	tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	ln -s "$$PWD/deploy" "$$tmp/deploy" && \
	mkdir "$$tmp/consumer" && \
	printf '%s\n' \
		'apiVersion: kustomize.config.k8s.io/v1beta1' \
		'kind: Kustomization' \
		'resources:' \
		'  - ../deploy' \
		'components:' \
		'  - ../deploy/monitoring' \
		> "$$tmp/consumer/kustomization.yaml" && \
	kubectl kustomize "$$tmp/consumer" > /dev/null

# The deep checks. They find what the small samples of a push can miss.
# No workflow runs them. AGENTS.md says what each one finds, how long it
# takes, when to run it, and what to do with a failure. Each one stops
# at the first failure. The seeds start at the time of the run, so each
# run is a new search. A target prints its seed, and a variable repeats it.
.PHONY: deep
deep: deep-histories deep-sqlite deep-models deep-cuts deep-faults deep-bits deep-pages deep-salvage deep-kills deep-repair deep-agent deep-race

NOW := $(shell date +%s)

# With SMALL_PAGES=1, the files in the checks have pages of 1,024 bytes
# instead of 4,096. A block of the disk then has several of them.
SMALL_PAGES ?=
STORE := $(if $(SMALL_PAGES),-tags smallpages )./store
AGENT := $(if $(SMALL_PAGES),-tags smallpages ).

HISTORIES_SECONDS ?= 3600
HISTORIES_FIRST ?= $(NOW)000000
WORKERS ?= 4

# A push replays a saved history for each planted fault. The first command
# searches for them again, and so shows that the search still finds faults.
.PHONY: deep-histories
deep-histories:
	go test -count=1 -timeout 60m -run '^TestTheSimulatorFindsEachPlantedBug$$' ./replica/simulate -search
	tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	go build -o "$$tmp/search" ./replica/simulate/search && \
	first=$(HISTORIES_FIRST) && end=$$(($$(date +%s) + $(HISTORIES_SECONDS))) && \
	while [ "$$(date +%s)" -lt "$$end" ]; do \
		echo "histories from seed $$first" && \
		"$$tmp/search" -from "$$first" -n 20000 -workers $(WORKERS) -save failure.json || exit 1; \
		first=$$((first + 20000)); \
	done

SQLITE_HISTORIES ?= 1000
SQLITE_FIRST ?= $(NOW)

.PHONY: deep-sqlite
deep-sqlite:
	go test -count=1 -timeout 30m -run '^TestTheSimulatorRunsOnSQLite$$' $(STORE) -simulate.seeds $(SQLITE_HISTORIES) -simulate.from $(SQLITE_FIRST)

MODELS ?= 300
MODELS_FIRST ?= $(NOW)

.PHONY: deep-models
deep-models:
	go test -count=1 -timeout 30m -run '^TestTriggersMatchTheModel$$' $(STORE) -model.seeds $(MODELS) -model.from $(MODELS_FIRST)

CUTS_FIRST ?= $(NOW)

.PHONY: deep-cuts
deep-cuts:
	@echo "power cuts with the seed $(CUTS_FIRST)"
	go test -count=1 -timeout 30m -run '^(TestPowerCuts|TestAPowerCutThatLosesABlockWithoutSalts)$$' -v $(STORE) -cuts.every 1 -cuts.seed $(CUTS_FIRST)

# This check has no seed, because it tries each fault there is.
.PHONY: deep-faults
deep-faults:
	go test -count=1 -timeout 2h -run '^TestAFaultAtEachPlace$$' $(STORE) -faults.every

# BITS is how many bits of each value to flip, and 0 is all of them. All
# of them need no seed.
BITS ?= 0

.PHONY: deep-bits
deep-bits:
	go test -count=1 -timeout 4h -run '^TestABitOfEverySyncTableIsRepaired$$' $(STORE) -bits $(BITS)

PAGE_BITS ?= 1000
PAGE_FIRST ?= $(NOW)

.PHONY: deep-pages
deep-pages:
	go test -count=1 -timeout 4h -run '^TestABitOfEveryPageIsRepaired$$' $(STORE) -page.bits $(PAGE_BITS) -page.seed $(PAGE_FIRST)

# SALVAGE_ROWS is how many rows each table has in the files with the
# known kinds of damage. A push uses fewer.
SALVAGE_ROWS ?= 4000
SALVAGES ?= 1000
SALVAGES_FIRST ?= $(NOW)

.PHONY: deep-salvage
deep-salvage:
	go test -count=1 -timeout 1h -run '^(TestSalvage|TestEveryReadOfAFoldedTreeEnds)$$' $(STORE) -salvage.rows $(SALVAGE_ROWS)
	go test -count=1 -timeout 1h -run '^TestSalvageOfRandomDamage$$' $(STORE) -salvage.seeds $(SALVAGES) -salvage.from $(SALVAGES_FIRST)

KILLS ?= 10000
KILLS_FIRST ?= $(NOW)

.PHONY: deep-kills
deep-kills:
	go test -count=1 -timeout 2h -run '^TestKilled(Processes|WhileItEmptiesTheLog)$$' $(STORE) -kills $(KILLS) -kills.seed $(KILLS_FIRST)

# The agents of this check need many inotify instances. Next to another test run
# on the same machine, it can end with "too many open files". A run that
# the limit cuts off does not show which cases passed, so the limit is long.
REPAIR_PAIRS ?= 40
REPAIR_FIRST ?= $(NOW)

.PHONY: deep-repair
deep-repair:
	go test $(RACE) -count=1 -timeout 4h -run '^(TestARepairAtEachFault|TestWhatHappensDuringARepair|TestAnOlderFileDuringARepair)$$' $(AGENT) -repair.every -repair.pairs $(REPAIR_PAIRS) -repair.seed $(REPAIR_FIRST)

AGENT_TIME ?= 10m
AGENT_SEED ?= $(NOW)

.PHONY: deep-agent
deep-agent:
	go test $(RACE) -count=1 -timeout 60m -v -run '^TestSoak$$' $(AGENT) -soak $(AGENT_TIME) -soak-seed $(AGENT_SEED)

# All tests of store/ side by side with the race detector, so it sees state that
# two tests share. The second command runs them one after the other, and fails
# when a test that calls oneGoroutine started another goroutine.
.PHONY: deep-race
deep-race:
	go test $(RACE) -count=1 -timeout 60m $(STORE)
	go test -count=1 -timeout 60m $(STORE) -run '^TestATestWithOneGoroutineStartsNoOther$$' -goroutines.check
