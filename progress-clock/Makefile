# CI and a workstation both run `make test`.

# A recipe that fails can leave a partly written target. make deletes
# it, so the next run builds it again.
.DELETE_ON_ERROR:

# The minimum line coverage, as a percentage. Raise it when the tests
# cover more. Do not lower it.
COVERAGE_FLOOR := 99

# cargo llvm-cov runs the tests and measures coverage in one run. The
# report command then writes that run's coverage as a Cobertura file.
.PHONY: test
test:
	cargo fmt --check
	cargo clippy --all-targets -- -D warnings
	cargo llvm-cov --all-targets --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path coverage-progress-clock.xml

# Writes the Cobertura file as an HTML page. The crate has no manual, so
# the site serves the page at coverage/progress-clock.html. The coverage
# tool is in brand's Go module, so the command runs from there.
.PHONY: coverage-report
coverage-report: coverage-progress-clock.xml
	cd ../brand && go run ./coverage -title progress-clock -root ../progress-clock \
		-label Rust -out ../progress-clock/coverage.html ../progress-clock/coverage-progress-clock.xml
