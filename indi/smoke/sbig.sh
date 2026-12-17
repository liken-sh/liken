#!/usr/bin/env bash
# Checks indi-sbig as drivers.sh checks every vendor image, and then that
# fxload runs as an upload pod of firmware-operator runs it: as user 1000
# on a read-only root with no capabilities and no network. libsbig opens
# stfga.bin through the /lib link, so this reads the file at that path.
#
# Usage: sbig.sh <image>, such as ghcr.io/liken-sh/indi-sbig:20261217-2
set -euo pipefail
image=$1

"$(dirname "$0")/drivers.sh" "$image"

docker run --rm --user 1000:1000 --read-only --cap-drop ALL --network none \
	--entrypoint fxload "$image" -V

name=$(docker create "$image" /none)
trap 'docker rm "$name" >/dev/null' EXIT
docker cp --follow-link "$name:/lib/firmware/stfga.bin" - >/dev/null
echo "fxload runs as user 1000, and /lib/firmware/stfga.bin is in the image"
