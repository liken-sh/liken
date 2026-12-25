#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" retire-ca; fi
add_probe
setup
overlap CERTIFICATE_LIFETIME=1h CA_LIFETIME=3h
began=$(date +%s)
start_watch
# The old CA stays for the lifetime of a leaf, one hour here, and a minute.
ca_step Steady 5400
took old_ca_retired
# The kubelet brings the new bundle to the pod with its next sync.
retry 300 present refused 1
took old_leaf_refused
for i in $(each_node); do await "$i" ack; done
writes_went_on retire "$began" $(seq -f 'node-%g' 1 "$NODES")
finish
