# The checks of studio-control.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 90

# The first clippy checks the program as the image has it, without the API
# server of the tests. The crate has no documentation tests, because their run
# would build every dependency once more.
test:
	cargo fmt --check
	cargo clippy --locked -- -D warnings
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-control.xml
