# The checks of the crate. The Go package in this directory is checked by
# `make -C .. test-go`.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test examples

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it.
COVERAGE_FLOOR ?= 95

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo test --doc --locked
	cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path ../coverage-recording.xml

# Writes the objects that the tests of the Go types read too.
examples:
	WRITE_EXAMPLES=1 cargo test --locked --test objects has_its_example
