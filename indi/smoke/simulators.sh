#!/usr/bin/env bash
# Takes one frame with the CCD simulator pointed at M42 and counts the
# stars in it. The simulator draws catalog stars through gsc, which it
# runs with popen and /bin/sh, so an empty frame means the catalog, the
# program, or the shell is missing.
#
# Usage: simulators.sh <image>
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"
image=$1

expect_upstream "$image"
expect_notices "$image" simulators
name=$(serve "$image" -v indi_simulator_telescope indi_simulator_ccd)
trap 'stop "$name"' EXIT
if ! grep -q 'listening to port 7624 ' < <(timeout 5s docker logs -f "$name" 2>&1); then
	echo "indiserver did not start listening on port 7624" >&2
	exit 1
fi
setprop "$name" "Telescope Simulator.CONNECTION.CONNECT=On" "CCD Simulator.CONNECTION.CONNECT=On"
# A switch can be on while the driver is still connecting. INDI reports Ok as 1.
if ! timeout 5s docker exec "$name" /usr/bin/indi_eval -w -t 5 \
	'"Telescope Simulator.CONNECTION.CONNECT" && "Telescope Simulator.CONNECTION._STATE" == 1 &&
	 "CCD Simulator.CONNECTION.CONNECT" && "CCD Simulator.CONNECTION._STATE" == 1'; then
	echo "the simulator connection failed" >&2
	exit 1
fi

# The simulator draws an empty frame at its default focal length of 0.
setprop "$name" "CCD Simulator.SCOPE_INFO.FOCAL_LENGTH;APERTURE=500;80"
setprop "$name" "CCD Simulator.UPLOAD_SETTINGS.UPLOAD_DIR;UPLOAD_PREFIX=/tmp;IMAGE_XXX"
setprop "$name" "CCD Simulator.UPLOAD_MODE.UPLOAD_LOCAL=On"
setprop "$name" "Telescope Simulator.TELESCOPE_PARK.UNPARK=On"
setprop "$name" "Telescope Simulator.ON_COORD_SET.TRACK=On"
setprop "$name" "Telescope Simulator.EQUATORIAL_EOD_COORD.RA;DEC=5.588;-5.39"
# The simulator advances right ascension at the sidereal rate during
# the slew, less than 0.01 hours in 30 seconds.
if ! timeout 30s docker exec "$name" /usr/bin/indi_eval -w -t 30 \
	'"Telescope Simulator.EQUATORIAL_EOD_COORD._STATE" == 1 &&
	 abs("Telescope Simulator.EQUATORIAL_EOD_COORD.RA" - 5.588) < 0.01 &&
	 abs("Telescope Simulator.EQUATORIAL_EOD_COORD.DEC" + 5.39) < 0.01'; then
	echo "the telescope simulator did not reach M42" >&2
	exit 1
fi

# This is the first exposure in a fresh container. Check that it starts
# idle so an earlier Ok cannot satisfy the wait.
getprop "$name" -1 'CCD Simulator.CCD_EXPOSURE._STATE' | grep -x Idle >/dev/null
setprop "$name" "CCD Simulator.CCD_EXPOSURE.CCD_EXPOSURE_VALUE=2"
if ! timeout 10s docker exec "$name" /usr/bin/indi_eval -w -t 10 \
	'"CCD Simulator.CCD_EXPOSURE._STATE" == 1'; then
	echo "the CCD simulator did not finish its exposure" >&2
	exit 1
fi
frame=$(mktemp)
docker cp "$name:/tmp/IMAGE_001.fits" "$frame"
python3 "$here/stars.py" "$frame"
rm -f "$frame"
