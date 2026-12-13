#!/usr/bin/env bash
# Starts the indi image once before it ships. Every core driver must
# load in the image and stay up, the packages must be the releases
# that package.toml states, and the simulators must serve a mount that
# a client connects and slews. The shim must refuse a name with no
# address, which proves it runs in the image. The image must hold the
# notices of the packages it took files from.
#
# Usage: indi.sh <image>
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"
image=$1

expect_upstream "$image"
expect_notices "$image" indi

# indi-bin also installs its tools, such as indi_getprop, which are not
# drivers.
id=$(docker create "$image")
files=$(docker export "$id" | tar -t)
docker rm "$id" >/dev/null
mapfile -t drivers < <(sed -n 's|^usr/bin/\(indi_[^/]*\)$|\1|p' <<<"$files" |
	grep -vE '^indi_(getprop|setprop|eval|getdevice|hid_test)$')
name=$(serve "$image" "${drivers[@]}")
trap 'stop "$name"' EXIT
expect_clean_log "$name"
echo "${#drivers[@]} drivers loaded"

stop "$name"
name=$(serve "$image" -v indi_simulator_telescope)
if ! grep -q 'listening to port 7624 ' < <(timeout 5s docker logs -f "$name" 2>&1); then
	echo "indiserver did not start listening on port 7624" >&2
	exit 1
fi
setprop "$name" "Telescope Simulator.CONNECTION.CONNECT=On"
# A switch can be on while the driver is still connecting. INDI reports Ok as 1.
if ! timeout 5s docker exec "$name" /usr/bin/indi_eval -w -t 5 \
	'"Telescope Simulator.CONNECTION.CONNECT" && "Telescope Simulator.CONNECTION._STATE" == 1'; then
	echo "the simulator connection failed" >&2
	exit 1
fi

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
getprop "$name" 'Telescope Simulator.EQUATORIAL_EOD_COORD.RA' 'Telescope Simulator.EQUATORIAL_EOD_COORD.DEC'

if out=$(docker run --rm --entrypoint /indi-shim "$image" 2>&1); then
	echo "the shim ran with no address" >&2
	exit 1
fi
grep -q 'host:port' <<<"$out"
