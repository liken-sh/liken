# The checks of the screen. The tests draw offscreen and in a real window
# under cage, a Wayland compositor, on its headless backend. They need cage,
# wlr-randr, and a Vulkan device, and Mesa's lavapipe is enough.

# A recipe that fails can leave a half-written target that is newer than
# its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

.PHONY: build test pictures

build:
	cargo build --release

# The minimum percentage of lines that the tests cover. Keep it about a
# point under the total in the report, so that a new platform's small
# differences don't fail the build.
COVERAGE_FLOOR ?= 95
COVERAGE_REPORT ?= ../coverage-screen.xml

test:
	cargo fmt --check
	cargo clippy --all-targets --locked -- -D warnings
# The image has the program without the `capture` feature, so these lines
# check that build too.
	cargo clippy --no-default-features --all-targets --locked -- -D warnings
	cargo test --no-default-features --locked
	cargo llvm-cov --all-targets --locked --fail-under-lines $(COVERAGE_FLOOR)
	cargo llvm-cov report --cobertura --output-path $(COVERAGE_REPORT)

# Writes a PNG file of every example, and of other surfaces and numbers of
# tracks, to look at after a change to the page.
PICTURES ?= target/pictures

pictures:
	mkdir -p $(PICTURES)
	STUDIO_SCREEN_PICTURES=$(abspath $(PICTURES)) cargo test --test examples
