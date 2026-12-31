# The checks of the line that control writes and the screen reads. They need
# nothing but the Rust toolchain.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Keep it about a
# point under the total in the report, so that a new platform's small
# differences don't fail the build.
COVERAGE_FLOOR ?= 95

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-screen-contract.xml
