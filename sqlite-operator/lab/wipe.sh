#!/usr/bin/env bash
# Make a new, empty file system in place of the one on a data disk. The guest
# has to be off. The new one keeps the name and the UUID, because the machine
# mounts it by them.
set -euo pipefail
[[ -f $1 && ! -e ${1%/*}/qemu.pid ]]
source "$(dirname "${BASH_SOURCE[0]}")/blocks.sh"
facts=$(debugfs -R stats "$part")
fact() { sed -n "s/^$1: *//p" <<< "$facts" | head -1; }
uuid=$(fact 'Filesystem UUID') label=$(fact 'Filesystem volume name')
blocks=$(fact 'Block count') size=$(fact 'Block size')
[[ $label != '<none>' ]] || label=
[[ $uuid =~ ^[a-f0-9-]{36}$ && $blocks =~ ^[0-9]+$ && $size =~ ^[0-9]+$ ]]
mkfs.ext4 -q -F -U "$uuid" -L "$label" -b "$size" -E "offset=$((start*512))" "$disk" "$blocks"
sync "$disk"
echo "New file system on $disk"
