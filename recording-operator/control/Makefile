# The checks of studio-control.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test test-lint test-coverage

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 95

test: test-lint test-coverage

# CI runs both at the same time. No build of one is of use to the other, because
# clippy only checks, and the counters of the coverage need a build of their own.
#
# The first clippy checks the program as the image has it, without the API
# server of the tests.
test-lint:
	cargo fmt --check
	cargo clippy --locked -- -D warnings
	cargo clippy --all-targets --locked -- -D warnings

# The crate has no documentation tests, because their run would build every
# dependency once more. The build with the counters doesn't optimize, which
# takes longer than it saves in the tests.
test-coverage:
	CARGO_PROFILE_DEV_OPT_LEVEL=0 cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-control.xml
