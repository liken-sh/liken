# The splitter's checks. They need the headers of PipeWire's client
# library and libclang, which Debian and Ubuntu have in the packages
# libpipewire-0.3-dev and libclang-dev. They need no OpenVINO: the program
# opens its library when it loads the model.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: build test

build:
	cargo build --release

# The minimum percentage of lines that the tests cover. The report leaves
# out src/client.rs, which needs a PipeWire daemon, and src/engine.rs,
# which needs OpenVINO and a model: smoke/run.sh covers both. Keep this
# about a point under the total in the report, so that a new platform's
# small differences don't fail the build.
COVERAGE_FLOOR ?= 94
COVERAGE_FLAGS := --ignore-filename-regex 'src/(client|engine)\.rs'

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
	cargo llvm-cov --all-targets --locked $(COVERAGE_FLAGS) \
		--fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report $(COVERAGE_FLAGS) --cobertura --output-path ../coverage-splitter.xml
