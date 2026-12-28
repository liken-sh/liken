# cargo llvm-cov runs the tests and fails when line coverage is under
# COVERAGE_FLOOR. No test opens a window: the tests draw the mark
# through a renderer that records its calls.

# Delete the target of a recipe that fails, so that the next build
# does not take a partly written file as current.
.DELETE_ON_ERROR:

# A percentage. Raise it when coverage rises, and never lower it.
COVERAGE_FLOOR := 95

test:
	cargo fmt --check
	cargo clippy --all-targets -- -D warnings
	cargo llvm-cov --all-targets --fail-under-lines $(COVERAGE_FLOOR)

# The directory of the fonts that the images ship. ../../fonts/fetch.sh
# downloads them to this one.
FONTS ?= ../../fonts/dist

# Shapes a sample of every script against the real fonts, in the three
# faces of the brand. It fails when a character that some font has draws
# as an empty box, and when Unifont draws one that another font has. CI
# does not run it, because it needs the download. Run it after a change
# to the fonts component, to the order in src/font.rs, or to the release
# of iced. It takes about 30 seconds.
test-fonts:
	FONTS=$(abspath $(FONTS)) cargo test --test real_fonts -- --ignored

.PHONY: test test-fonts
