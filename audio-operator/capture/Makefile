# The checks of the capture server. They need the headers of PipeWire's client
# library and libclang, which Debian and Ubuntu have in the packages
# libpipewire-0.3-dev and libclang-dev.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: test

# The minimum percentage of lines that the tests cover. Raise it when the
# tests cover more, and don't lower it. The report leaves out src/pipewire.rs,
# the client of PipeWire: the smoke check of the image covers it, and so does
# `make test-capture` in the directory above.
COVERAGE_FLOOR ?= 90

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked --ignore-filename-regex '(pipewire|tests)\.rs$$' --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --ignore-filename-regex '(pipewire|tests)\.rs$$' --cobertura --output-path ../coverage-capture.xml
