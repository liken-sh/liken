#!/bin/sh
# Writes the record of the C library that the program links statically
# into one directory tree, for the image.
#
# Usage: static-libc.sh <out>
#
# The program links glibc and GCC's runtime from the builder's Debian
# packages, and its binary names neither. The LGPL of glibc asks for the
# copyright notice, and for the source of the version that is in the
# binary. So the tree has, as every image on Debian packages does:
#
#   usr/share/doc/<package>/copyright     the notice of each package
#   usr/share/common-licenses/            the licenses that it names
#   usr/share/doc/liken/astrophotography-operator-frames.packages
#                                         each package, its version, and
#                                         where its source is
#   var/lib/dpkg/status.d/<package>       the record that syft and Trivy
#                                         read, to match advisories
#   etc/os-release                        the distribution of the packages
set -eu

out=$1

# The package that has each archive that the linker reads.
packages=$(for archive in libc.a libgcc.a libgcc_eh.a; do
	dpkg -S "$(realpath "$(gcc -print-file-name=$archive)")"
done | cut -d: -f1 | sort -u)

list=$out/usr/share/doc/liken/astrophotography-operator-frames.packages
mkdir -p "$out/usr/share/doc/liken" "$out/var/lib/dpkg/status.d" "$out/etc"
cp -L /etc/os-release "$out/etc/os-release"
cp -a --parents /usr/share/common-licenses "$out"
cat >"$list" <<TEXT
/frames in ghcr.io/liken-sh/astrophotography-operator-frames links the static
libraries of the packages below. /usr/share/doc/<package>/copyright states
the copyright and the license of each package, and
/usr/share/common-licenses holds the license texts that those files name.

https://snapshot.debian.org/package/<source>/<source version>/ has the
source of each package. Dockerfile.frames in
https://github.com/liken-sh/liken/tree/main/astrophotography-operator builds the
program again with another version of them.

<package> <version> <source> <source version>
TEXT
for package in $packages; do
	mkdir -p "$out/usr/share/doc/$package"
	cp -L "/usr/share/doc/$package/copyright" "$out/usr/share/doc/$package/copyright"
	dpkg-query -W -f '${Package} ${Version} ${source:Package} ${source:Version}\n' "$package" >>"$list"
	dpkg-query -s "$package" >"$out/var/lib/dpkg/status.d/$package"
done
