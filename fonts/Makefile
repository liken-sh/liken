# The fonts of the image, on a workstation. The build of the image runs
# fetch.sh itself, so this Makefile is for a check by hand that reads
# the fonts from disk.
.DELETE_ON_ERROR:

.PHONY: fonts clean

# Put every font in dist/noto and dist/unifont. A second run downloads
# only the fonts whose digest does not match pin.toml.
fonts:
	./fetch.sh

clean:
	rm -rf dist
