# The recorder's checks. They need the headers of PipeWire's client
# library and libclang, which Debian and Ubuntu have in the packages
# libpipewire-0.3-dev and libclang-dev.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: build test

build:
	cargo build --release

# The minimum percentage of lines that the tests cover. The report leaves out
# the program that plays the smoke check's signal, and the crates beside this
# one, which have reports of their own. Keep
# this about a point under the total in the report, so that a new
# platform's small differences don't fail the build.
COVERAGE_FLOOR ?= 95
COVERAGE_FLAGS := --ignore-filename-regex '(smoke/|/chord/|/chord-ear/|/hearing/|/playback/)'

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked $(COVERAGE_FLAGS) \
		--fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report $(COVERAGE_FLAGS) \
		--cobertura --output-path ../coverage-recorder.xml
