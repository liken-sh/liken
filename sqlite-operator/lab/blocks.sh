#!/usr/bin/env bash
# Sourced by the scripts that need the place of a file on a raw data disk.
# The file system has to be frozen, or its guest off after a freeze.
set -euo pipefail
disk=$1
dir=$2
part=$dir/partition.raw
trap 'rm -f "$part"' EXIT
start=$(sfdisk --json "$disk" | jq -er '.partitiontable | select(.sectorsize==512) | .partitions[] | select(.name=="liken:podStorage") | .start')
[[ $start =~ ^[0-9]+$ ]]
dd if="$disk" of="$part" bs=1M skip="$((start*512))B" conv=sparse status=none

# on_disk prints the place on the disk of a byte of a file.
on_disk() {
    local block physical
    block=$(debugfs -R stats "$part" | awk '/^Block size:/ {print $3}')
    [[ $block =~ ^[0-9]+$ ]]
    physical=$(debugfs -R "bmap $1 $(($2/block))" "$part")
    [[ $physical =~ ^[1-9][0-9]*$ ]]
    echo "$((start*512+physical*block+$2%block))"
}
