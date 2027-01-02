# The checks of the crate supervise. The Go packages of this directory have their checks in ../Makefile.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 89

.PHONY: test
test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-supervise.xml
