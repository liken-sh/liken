#!/usr/bin/env bash
# Checks the sqlite-operator image before it ships.
#
# Usage: sqlite-operator.sh <image>
#
#   <image>  the full reference of the sqlite-operator image, for
#            example ghcr.io/liken-sh/sqlite-operator:2026.10.02-001.
#            The image must be in the local Docker daemon.
set -euo pipefail
export LC_ALL=C

image=$1

"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/go/LICENSE \
  usr/share/doc/github.com/ncruces/go-sqlite3/LICENSE

work=$(mktemp -d)
keeper=
trap '[ -z "$keeper" ] || docker rm --force "$keeper" > /dev/null; rm -rf "$work"' EXIT

container=$(docker create "$image")
docker export "$container" | tar -t | sed 's|^|/|; s|/$||' | sort -u > "$work/image-files.txt"
docker rm "$container" > /dev/null

grep -qx /sqlite-operator "$work/image-files.txt" \
  || { echo "the image has no /sqlite-operator"; exit 1; }

# The image is the binary on scratch, so a shell or a library directory
# means the build copied in more. The export also lists paths that the
# container runtime adds, so the check lists the paths that must be
# absent and does not compare the whole list.
for path in /bin /sbin /lib /lib64 /usr/bin /usr/sbin /usr/lib
do
  if grep -qx "$path" "$work/image-files.txt"; then
    echo "the image has $path, but it should hold only /sqlite-operator"
    exit 1
  fi
done

# Each subcommand that a manifest, a keeper pod, or the kubectl plugin
# runs. With no cluster, no agent, and no input, each one must fail with
# an error of its own. The usage line, or an error about a subcommand
# that is not linked, means that the program does not have the
# subcommand. A subcommand that is still running after 20 seconds passes.
for subcommand in operator agent plugin read
do
  read -ra args <<< "$subcommand"
  status=0
  timeout 20 docker run --rm --network none "$image" "${args[@]}" > "$work/output" 2>&1 || status=$?
  if [ "$status" -eq 0 ] || grep -Eq 'usage:|not linked' "$work/output"; then
    echo "sqlite-operator $subcommand exited with $status:"
    cat "$work/output"
    exit 1
  fi
done

# A keeper runs until its pod ends, as the user and with the read-only
# root of its pod, and then exits with 0.
# The kernel drops a SIGTERM that comes before the program handles it,
# because the program is PID 1, so the check sends the signal again.
keeper=$(docker run --detach --user 65534 --read-only --network none --cap-drop ALL "$image" keeper)
for _ in 1 2 3 4 5
do
  docker kill --signal TERM "$keeper" > /dev/null 2>&1 || true
  if status=$(timeout 2 docker wait "$keeper"); then break; fi
  status="still running"
done
[ "$status" = 0 ] \
  || { echo "after a SIGTERM the keeper's status is $status, not 0"; docker logs "$keeper"; exit 1; }
