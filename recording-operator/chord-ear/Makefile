# The checks of the crate that finds chords in sound.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 98

# The tests with minutes of music take 20 seconds, and with the counters of the
# coverage ten times as long. So those only count the ones that are short.
test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo test --locked
	cargo llvm-cov clean --workspace
	cargo llvm-cov --no-report --lib --examples --test garbage --locked
	cargo llvm-cov --no-report --test ear --locked -- recorded clock later::a_net_can
	cargo llvm-cov report --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-chord-ear.xml
