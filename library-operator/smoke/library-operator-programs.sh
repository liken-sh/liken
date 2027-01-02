#!/usr/bin/env bash
# Proves the library-operator-programs image before it ships.
#
# Usage: library-operator-programs.sh <image>
#
#   <image>  the full reference of the programs image, for example
#            ghcr.io/liken-sh/library-operator-programs:2027.01.02-001.
#            The image must be in the local Docker daemon.
#
# The program is static, and the image has nothing else to run. What can
# break invisibly is a file that the image lacks, so the check names the CA
# bundle, and one mode runs as the operator starts it.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes, and the CA bundle that HTTPS needs.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html \
  usr/share/doc/mozilla-ca/copyright \
  etc/ssl/certs/ca-certificates.crt

docker run --rm "$image" --help

# The Jellyfin role with no broker and no Jellyfin. Its webhook server
# answers the kubelet's probe before either is there.
id=$(docker run --detach --publish 127.0.0.1::8080 \
  --env LIBRARY_NAMESPACE=smoke --env LIBRARY_CATALOG_NAME=smoke \
  --env LIBRARY_BUS_ADDRESS=mqtt://127.0.0.1:1 \
  --env LIBRARY_JELLYFIN_URL=http://127.0.0.1:1 "$image" jellyfin)
trap 'docker rm --force "$id" >/dev/null' EXIT
address=$(docker port "$id" 8080/tcp | head -1)
curl -fsS --retry 10 --retry-delay 1 --retry-all-errors --max-time 20 "http://$address/healthz"

# The stop signal ends the role with success.
docker stop --time 20 "$id" >/dev/null
test "$(docker inspect --format '{{.State.ExitCode}}' "$id")" = 0
