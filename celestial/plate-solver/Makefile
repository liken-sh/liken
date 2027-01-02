# CI and a workstation both run these targets.

# A recipe that fails can leave a partly written target. make deletes
# it, so the next run builds it again.
.DELETE_ON_ERROR:

.PHONY: test
test: test-rust

# The minimum line coverage of the server and of questions/, as a percentage. Raise it when
# the tests cover more. Do not lower it.
COVERAGE_FLOOR := 96

# cargo llvm-cov runs the tests and measures coverage in one run. The
# report command then writes that run's coverage as a Cobertura file.
.PHONY: test-rust
test-rust:
	cargo fmt --all --check
	cargo clippy --workspace --all-targets --locked -- -D warnings
	cargo llvm-cov --workspace --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path coverage-plate-solver.xml

# Writes the answers in tests/answers/ again, from the questions in the same
# files. Run it after a change to the calculations, and read the
# diff before you commit it.
.PHONY: answers
answers:
	PLATE_SOLVER_WRITE_ANSWERS=1 cargo test --test answers

# Writes the coverage as an HTML page. The component has no manual, so the
# site serves the page at coverage/plate-solver.html. The coverage tool is
# in brand's Go module, so the command runs from there.
.PHONY: coverage-report
coverage-report: coverage-plate-solver.xml
	cd ../../brand && go run ./coverage -title plate-solver -root ../celestial/plate-solver \
		-label Rust -out ../celestial/plate-solver/coverage.html \
		../celestial/plate-solver/coverage-plate-solver.xml

coverage-plate-solver.xml:
	$(MAKE) test-rust
