#!/bin/sh
# Writes the notices of the patched celestial-solver into the tree that
# notices/cargo.sh writes. cargo.sh leaves out a crate that cargo takes
# from a directory, because the other crates of that kind are liken's own.
#
# The crate has no license file. Its Cargo.toml states its license and its
# authors, and cargo.sh uses the same file for a crate without one. The
# Apache License asks for a notice in each file that was changed. The image
# has no source files, so CHANGES has the notice, and the patches have each
# change.
#
# Usage: notices.sh <out>
set -eu

here=$(cd "$(dirname "$0")" && pwd)
version=$(cat "$here/VERSION")
doc=$1/usr/share/doc/celestial-solver-$version
mkdir -p "$doc"
cp "$here/source/Cargo.toml" "$here/star-list.patch" "$here/one-star-once.patch" "$doc/"
{
    echo "The liken project changed the celestial-solver $version in this program."
    echo "These files of the published crate are different:"
    echo
    sed -n 's#^+++ b/celestial-solver/##p' "$here"/*.patch | sort -u
    echo
    echo "star-list.patch and one-star-once.patch have the changes."
} >"$doc/CHANGES"
