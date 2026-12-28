#!/bin/sh
# Copies PipeWire's client library, and every file that it opens at
# runtime, into one directory tree. Run it in a builder that has the
# Debian packages installed, with the output directory as the argument.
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

# ldd can't report a module that the library opens by name, so each one
# is listed. The modules are the ones that client.conf names for a
# client that opens a stream. client.conf marks rt as optional. With
# it, the data thread asks for realtime priority, and runs at normal
# priority when the pod may not have it. The player loads profiler itself, to
# hear the clock of the Source.
#
# The recorder binary links libpipewire and libgcc_s, which the C
# library loads for a panic's stack trace. audioconvert is the converter
# in every stream, even one that needs no conversion, and support has
# the event loop and the logger.
seeds="
$lib/libpipewire-0.3.so.0
$lib/libgcc_s.so.1
$lib/libm.so.6
$lib/pipewire-0.3/libpipewire-module-adapter.so
$lib/pipewire-0.3/libpipewire-module-client-device.so
$lib/pipewire-0.3/libpipewire-module-client-node.so
$lib/pipewire-0.3/libpipewire-module-metadata.so
$lib/pipewire-0.3/libpipewire-module-profiler.so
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
notices "$out" recording-operator-recorder
