# The checks of the capture server.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 90

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked --ignore-filename-regex '(fake|tests)\.rs$$' --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --ignore-filename-regex '(fake|tests)\.rs$$' --cobertura --output-path ../coverage-capture.xml
