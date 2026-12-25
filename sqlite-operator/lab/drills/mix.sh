#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" mix; fi
setup
RANDOM=$SEED
start=$SECONDS
while ((SECONDS-start<MIX_SECONDS)); do
    i=$((RANDOM%(NODES-1)+2))
    fault=$((RANDOM%4))
    echo "At $((SECONDS-start))s fault $fault on node-$i"
    case $fault in
        0) power_write "$i" ;;
        1) partition peers "$i" 1; await "$i"; await 1; heal; start_watch ;;
        2) partition slow "$i" 1; await "$i"; await 1; heal; start_watch ;;
        3) snapshot "$i"; await "$i" ack; restore "$i" ;;
    esac
    await "$i" ack
    took fault_to_durable
done
finish
