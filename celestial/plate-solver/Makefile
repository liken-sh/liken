# CI and a workstation both run these targets. CI runs test-rust and
# test-go in jobs of their own.

# A recipe that fails can leave a partly written target. make deletes
# it, so the next run builds it again.
.DELETE_ON_ERROR:

.PHONY: test
test: test-rust test-go

# Every cargo command needs the patched crate that this writes.
.PHONY: celestial-solver
celestial-solver:
	celestial-solver/fetch.sh

# The minimum line coverage of the server, as a percentage. Raise it when
# the tests cover more. Do not lower it.
COVERAGE_FLOOR := 96

# cargo llvm-cov runs the tests and measures coverage in one run. The
# report command then writes that run's coverage as a Cobertura file.
.PHONY: test-rust
test-rust: celestial-solver
	cargo fmt --check
	cargo clippy --all-targets -- -D warnings
	cargo llvm-cov --all-targets --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path coverage-plate-solver.xml

# A package with no test file adds nothing to the coverage profile, so
# the coverage gate cannot see it. This command lists such packages, and
# test-go fails if it prints any.
UNTESTED_PACKAGES := go list -f '{{if not (or .TestGoFiles .XTestGoFiles)}}{{.ImportPath}}{{end}}' ./...

# An operator that imports the client gets every module that the client
# imports. This command lists them, and test-go fails if it prints any.
IMPORTED_MODULES := go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./...

.PHONY: test-go
test-go:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	test -z "$$($(UNTESTED_PACKAGES))" || { echo 'packages with no test file:'; $(UNTESTED_PACKAGES); exit 1; }
	test -z "$$($(IMPORTED_MODULES))" || { echo 'the client imports these modules, want none:'; $(IMPORTED_MODULES); exit 1; }
	go vet ./...
	go test -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out ./...
	go tool go-test-coverage --config=.testcoverage.yml

# Writes the default answers of the Go fake again, from the questions in
# the same files. Run it after a change to the calculations, and read the
# diff before you commit it.
.PHONY: answers
answers: celestial-solver
	PLATE_SOLVER_WRITE_ANSWERS=1 cargo test --test answers

# Writes both coverage files as one HTML page. The component has no
# manual, so the site serves the page at coverage/plate-solver.html. The
# coverage tool is in brand's Go module, so the command runs from there.
.PHONY: coverage-report
coverage-report: coverage.out coverage-plate-solver.xml
	cd ../../brand && go run ./coverage -title plate-solver -root ../celestial/plate-solver \
		-label Rust -label Go -out ../celestial/plate-solver/coverage.html \
		../celestial/plate-solver/coverage-plate-solver.xml ../celestial/plate-solver/coverage.out
