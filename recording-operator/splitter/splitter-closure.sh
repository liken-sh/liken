#!/bin/sh
# Copies PipeWire's client library, OpenVINO's runtime for the processor,
# and every file that they open at runtime, into one directory tree. Run it
# in a builder that has the Debian packages installed, with the output
# directory and OpenVINO's archive as the arguments.
#
# collect, notices, and $lib, the multiarch library directory, come from
# vulkan/closure.sh, which the Dockerfile copies in from the build
# context named builder.
set -eu

# The hook runs shellcheck in the component's directory, so this path
# starts there.
# shellcheck source=../vulkan/closure.sh
. "$(dirname "$0")/closure.sh"

out=$1
archive=$2

# ldd can't report a module that the library opens by name, so each one
# is listed. recorder/recorder-closure.sh says what each of PipeWire's
# files is for.
#
# The splitter opens OpenVINO's library by name, so ldd doesn't report
# what that needs either: libstdc++ for all of it, and for oneTBB the two
# names libdl.so.2 and libpthread.so.0, which are empty libraries in
# today's glibc.
seeds="
$lib/libpipewire-0.3.so.0
$lib/libgcc_s.so.1
$lib/libstdc++.so.6
$lib/libm.so.6
$lib/libdl.so.2
$lib/libpthread.so.0
$lib/pipewire-0.3/libpipewire-module-adapter.so
$lib/pipewire-0.3/libpipewire-module-client-device.so
$lib/pipewire-0.3/libpipewire-module-client-node.so
$lib/pipewire-0.3/libpipewire-module-metadata.so
$lib/pipewire-0.3/libpipewire-module-protocol-native.so
$lib/pipewire-0.3/libpipewire-module-rt.so
$lib/pipewire-0.3/libpipewire-module-session-manager.so
$lib/spa-0.2/audioconvert/libspa-audioconvert.so
$lib/spa-0.2/support/libspa-support.so
"

# libpipewire can't create a context without client.conf.
data="
/usr/share/pipewire/client.conf
"

collect "$out" "$seeds" "$data"
notices "$out" recording-operator-splitter

work=$(mktemp -d)
tar -xzf "$archive" -C "$work" --strip-components=1

# The core, its C API, the ONNX frontend, the processor's plugin, and the
# plugin's thread pool. OpenVINO opens each plugin from the directory of
# libopenvino.so, so they all go to one directory. The patterns have every
# version suffix, so a new release needs no change here.
openvino=$out/opt/openvino/lib
mkdir -p "$openvino"
for pattern in \
	'lib/intel64/libopenvino.so*' \
	'lib/intel64/libopenvino_c.so*' \
	'lib/intel64/libopenvino_onnx_frontend.so*' \
	'lib/intel64/libopenvino_intel_cpu_plugin.so' \
	'3rdparty/tbb/lib/libtbb.so.12*'; do
	# A pattern without a match stays as it is, and cp fails on it.
	# shellcheck disable=SC2086 # the shell has to expand the pattern
	cp -a "$work"/runtime/$pattern "$openvino/"
done

# The licenses of these files ask that their notices travel with them.
mkdir -p "$out/usr/share/doc/openvino"
cp -a "$work/docs/licensing/." "$out/usr/share/doc/openvino/"
cp "$work/runtime/3rdparty/tbb/TBB-LICENSE" "$out/usr/share/doc/openvino/"
rm -rf "$work"

# A missing library would otherwise show only when a pod loads the model.
find "$openvino" -type f -name '*.so*' | while read -r file; do
	listing=$(chroot "$out" /lib64/ld-linux-x86-64.so.2 \
		--library-path /opt/openvino/lib --list "${file#"$out"}")
	if printf '%s\n' "$listing" | grep 'not found' >&2; then
		echo "splitter-closure.sh: ${file#"$out"} needs a library that the image doesn't have" >&2
		exit 1
	fi
done
