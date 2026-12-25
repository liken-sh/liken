#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" overlap-ca; fi
add_probe
setup
overlap
finish
# The old CA leaves the bundles only after the longest leaf that it can have
# signed. retire-ca waits for that with short leaves, and the reset after this
# drill ends the rotation as after a compromise.
