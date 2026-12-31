# The checks of the crate. The Go package in this directory is checked by
# `make -C .. test-go`.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 99

# The sets of held keys take half a minute with the counters of the coverage,
# and 3 seconds without. So they have a run of their own. The run with the
# counters doesn't optimize: rustc puts small functions into their callers, and
# llvm-cov then says that nobody called them.
test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo test --locked
	CARGO_PROFILE_DEV_OPT_LEVEL=0 cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR) \
		-- --skip held_keys_have_the_same_chords
	cargo llvm-cov report --cobertura --output-path ../coverage-chord.xml
