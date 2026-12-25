#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" renewal; fi
# The API server accepts no leaf shorter than an hour, and the operator no CA
# shorter than three leaves. The CA that signs already keeps its lifetime, so
# this drill renews leaves and rotates no CA.
operator_with CERTIFICATE_LIFETIME=1h CA_LIFETIME=3h
add_probe
setup
target=$(pod "$system" "$label" 1)
agent_id() {
    kube -n "$system" get pod "$target" -o json |
        jq -er '.status.containerStatuses[] | select(.name=="agent") | .containerID'
}
original_id=$(agent_id)
leaf_of 1 >"$out/first.json"
delay=$(($(jq -er .Expires "$out/first.json")+1-$(date +%s)))
((delay>0 && delay<=3960))
# Expiration is the condition. Only a new certificate can work then.
hold "$delay"
[[ $(pod "$system" "$label" 1) == "$target" && $(agent_id) == "$original_id" ]]
leaf_of 1 >"$out/second.json"
jq -se '.[0].Serial!=.[1].Serial and .[1].Expires>.[0].Expires' "$out/first.json" "$out/second.json"
await 1 ack
finish
