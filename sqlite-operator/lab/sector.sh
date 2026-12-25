#!/usr/bin/env bash
# Print the sector of the data disk that has the value of the marker in a
# database file. Its guest runs, with the file system frozen.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/blocks.sh"
debugfs -R "dump $3 $dir/kept.sqlite" "$part"
offset=$(LC_ALL=C grep -aboF sqlite-lab-bit-marker-314159 "$dir/kept.sqlite" | cut -d: -f1)
[[ $offset =~ ^[0-9]+$ ]]
at=$(on_disk "$3" "$offset")
[[ $(dd if="$disk" bs=1 skip="$at" count=28 status=none) == sqlite-lab-bit-marker-314159 ]]
echo "$((at/512))"
