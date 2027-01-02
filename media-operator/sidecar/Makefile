# The checks of the crate media-sidecar.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 95

# The run with the counters doesn't optimize: rustc puts small functions into
# their callers, and llvm-cov then says that nobody called them.
test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
# A program that an earlier run built from other sources would count as not covered.
	cargo llvm-cov clean --workspace
	CARGO_PROFILE_DEV_OPT_LEVEL=0 cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-sidecar.xml
