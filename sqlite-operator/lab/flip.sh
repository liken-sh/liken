#!/usr/bin/env bash
# Flip one bit inside a checkpointed SQLite file: in the value of the marker, in
# its key in the index, or in the type of the first page. With "early", flip one
# in the value of each row of the request /early. Never search the raw
# disk for them, because the disk has stale copies.
set -euo pipefail
uid=$3
what=$4
[[ $uid =~ ^[a-f0-9-]{36}$ && -f $1 && ! -e ${1%/*}/qemu.pid ]]
source "$(dirname "${BASH_SOURCE[0]}")/blocks.sh"
path=/sqlite/copies/$uid/database.sqlite
flip() {
    local offset=$1 was=$2 now=$3 at
    [[ $offset =~ ^[0-9]+$ ]]
    at=$(on_disk "$path" "$offset")
    [[ $(dd if="$disk" bs=1 skip="$at" count=1 status=none) == "$was" ]]
    printf %s "$now" | dd of="$disk" bs=1 seek="$at" conv=notrunc,fsync status=none
    printf 'Flipped byte %d of %s at disk offset %d\n' "$offset" "$path" "$at"
}
debugfs -R "dump $path $dir/before.sqlite" "$part"
case $what in
    early)
        read -r rows unsealed < <(state/workload early-rows "$dir/before.sqlite")
        echo "Rows without a checksum: $unsealed of $rows"
        ((rows>=8))
        # An old copy of a row in a free part of a page does no harm.
        while IFS=: read -r offset _; do flip "$offset" s r; done \
            < <(LC_ALL=C grep -aoEb 'sqlite-lab-early-[0-9]+-314159' "$dir/before.sqlite")
        exit ;;
    # ASCII s (0x73) -> r (0x72).
    value)
        was=s now=r
        offset=$(LC_ALL=C grep -aboF sqlite-lab-bit-marker-314159 "$dir/before.sqlite" | cut -d: -f1) ;;
    # ASCII m (0x6d) -> l (0x6c). Only a check of the index finds this.
    index)
        was=m now=l
        offset=$(state/workload index-offset "$dir/before.sqlite" sqlite_autoindex_edits_1 marker) ;;
    # The type 5 or 13 -> 4 or 12, which no page has. SQLite finds this when it
    # opens the file.
    page)
        # A page in the log would hide the damage.
        grep -Eq '^User:.* Size: 0$' <<< "$(debugfs -R "stat $path-wal" "$part")"
        offset=100
        was=$(dd if="$dir/before.sqlite" bs=1 skip=100 count=1 status=none)
        case $was in
            $'\x05') now=$'\x04' ;;
            $'\x0d') now=$'\x0c' ;;
            *) exit 1 ;;
        esac ;;
    *) exit 2 ;;
esac
flip "$offset" "$was" "$now"
