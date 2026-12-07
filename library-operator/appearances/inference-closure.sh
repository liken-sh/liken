#!/bin/sh
# Collects the inference runtime of `appearances` into one directory
# tree: OpenVINO's runtime with its CPU and GPU plugins and its ONNX
# frontend, and Intel's OpenCL runtime for the GPU plugin. The tree is
# one layer of the library-operator-appearances image, on the ffmpeg
# base.
#
# Usage: inference-closure.sh <out> <base> <openvino archive> <deb>...
#
# OpenVINO is not in Debian. sid, the suite the bases install from,
# holds Intel's OpenCL runtime at an older release than the one the
# Dockerfile names. So both runtimes come from Intel's own release
# files, which the Dockerfile fetches and checks by sha256. The script copies named
# files, not packages: the archive holds every plugin and frontend
# OpenVINO builds, and the image needs four of them.
#
# The files keep the paths their release gives them. OpenVINO's go to
# /opt/openvino/lib, flat, because the runtime opens each plugin from
# the directory that holds libopenvino.so. Intel's packages install
# the OpenCL driver under the multiarch directory and the graphics
# compiler under /usr/local/lib. The image names both directories
# outside the multiarch one in LD_LIBRARY_PATH.
set -eu

out=$1
base=$2
archive=$3
shift 3

lib=/usr/lib/x86_64-linux-gnu

work=$(mktemp -d)
mkdir -p "$work/openvino" "$work/intel"
tar -xzf "$archive" -C "$work/openvino" --strip-components=1
for deb in "$@"; do
	dpkg-deb -x "$deb" "$work/intel"
done

# The OpenVINO core, its C API, the CPU and GPU plugins, and the ONNX
# frontend, each with its links. The runtime finds a frontend by its
# file name in its own directory. The NPU, AUTO, HETERO, and BATCH
# plugins and the other frontends stay out: `appearances` names the
# CPU or the GPU and reads ONNX alone. oneTBB is the CPU plugin's thread
# pool. libtbbbind and hwloc only pin threads to NUMA nodes, and
# oneTBB runs without them.
mkdir -p "$out/opt/openvino/lib"
runtime=$work/openvino/runtime/lib/intel64
for name in \
	libopenvino.so.2026.5.0 libopenvino.so.2650 libopenvino.so \
	libopenvino_c.so.2026.5.0 libopenvino_c.so.2650 libopenvino_c.so \
	libopenvino_onnx_frontend.so.2026.5.0 libopenvino_onnx_frontend.so.2650 libopenvino_onnx_frontend.so \
	libopenvino_intel_cpu_plugin.so \
	libopenvino_intel_gpu_plugin.so; do
	cp -a "$runtime/$name" "$out/opt/openvino/lib/"
done
cp -a "$work/openvino/runtime/3rdparty/tbb/lib/libtbb.so.12.13" \
	"$work/openvino/runtime/3rdparty/tbb/lib/libtbb.so.12" \
	"$out/opt/openvino/lib/"

# Intel's OpenCL driver (NEO), its memory manager (gmmlib), the ICD
# file that tells the OpenCL loader where the driver is, and the
# graphics compiler (IGC) that the driver opens by name to compile
# the GPU plugin's kernels. The loader, libOpenCL.so.1, is in the
# ffmpeg base already.
for path in \
	"$lib/intel-opencl/libigdrcl.so" \
	"$lib/libigdgmm.so.12" "$lib/libigdgmm.so.12.10.2" \
	/etc/OpenCL/vendors/intel.icd \
	/usr/local/lib/libigc.so.2 /usr/local/lib/libigc.so.2.43.9+1794319455 \
	/usr/local/lib/libigdfcl.so.2 /usr/local/lib/libigdfcl.so.2.43.9+1794319455 \
	/usr/local/lib/libopencl-clang2.so.22.1; do
	mkdir -p "$out$(dirname "$path")"
	cp -a "$work/intel$path" "$out$path"
done

# The ffmpeg base holds Debian's build of gmmlib, which its media
# driver links, and the libigdgmm.so.12 link above replaces the base's
# link. When Debian's release is not Intel's, the base's library file
# has another name, so it would stay in the image beside Intel's, and
# no dpkg record would name it, because the record below replaces the
# base's. A scanner reads the records, so it would not see that file.
# Each such file becomes a link to Intel's file here, and the layer
# puts the link in the file's place. The image then holds one gmmlib,
# the one that the record names.
intel_gmm=$(readlink "$out$lib/libigdgmm.so.12")
for old in "$base$lib"/libigdgmm.so.12.*; do
	[ -e "$old" ] || continue
	name=$(basename "$old")
	[ -e "$out$lib/$name" ] || ln -s "$intel_gmm" "$out$lib/$name"
done

# Each license of the files above asks that its notice travel with
# them, and the copies above leave the notices behind. The archive's
# docs/licensing/ holds Intel's distribution license, which covers the
# OpenVINO runtime's libraries, and the notices of the third-party code
# in them. TBB carries its own license file. Intel's two Debian packages
# each carry a copyright file, and the graphics compiler carries one
# NOTICES.txt that covers both of its packages.
mkdir -p "$out/usr/share/doc/openvino" "$out/usr/share/doc/intel-graphics-compiler"
cp -a "$work/openvino/docs/licensing/." "$out/usr/share/doc/openvino/"
cp "$work/openvino/runtime/3rdparty/tbb/TBB-LICENSE" "$out/usr/share/doc/openvino/"
for package in intel-opencl-icd libigdgmm12; do
	mkdir -p "$out/usr/share/doc/$package"
	cp "$work/intel/usr/share/doc/$package/copyright" "$out/usr/share/doc/$package/"
done
cp "$work/intel/usr/local/lib/igc2/NOTICES.txt" "$out/usr/share/doc/intel-graphics-compiler/"

# syft and Trivy list an image's packages from dpkg's records, and the
# copies above install no package, so without a record a scan lists
# none of Intel's packages and matches no advisory against them. The
# ffmpeg base keeps one record for each package in
# /var/lib/dpkg/status.d/, the layout that vulkan/closure.sh writes,
# and this script writes the same two files for each package it took a
# file from. vulkan/closure.sh copies the stanza from the builder's
# dpkg status, and these packages are not installed on the builder, so
# the stanza here is the package's control file with the Status line
# that dpkg adds on install. The md5sums keep the lines of the files
# above, so a scanner knows which package owns each one. A record from
# here replaces the base's record of the same package, such as
# libigdgmm12, because the file in the image is Intel's.
status=$out/var/lib/dpkg/status.d
mkdir -p "$status"
for deb in "$@"; do
	package=$(dpkg-deb -f "$deb" Package)
	dpkg-deb --ctrl-tarfile "$deb" | tar -xO ./md5sums | while read -r sum path; do
		if [ -f "$out/$path" ]; then
			printf '%s  %s\n' "$sum" "$path"
		fi
	done >"$status/$package.md5sums"
	if [ ! -s "$status/$package.md5sums" ]; then
		rm "$status/$package.md5sums"
		continue
	fi
	{
		printf 'Package: %s\nStatus: install ok installed\n' "$package"
		dpkg-deb -f "$deb" | grep -v '^Package:'
	} >"$status/$package"
done

# oneTBB names libdl.so.2 and libpthread.so.0, and no program in the
# base names either. glibc 2.34 moved their contents into libc.so.6 and
# keeps the two names as empty libraries for programs that old link
# lines built, so the image needs the names and nothing else. Each name
# links to the base's own libc.so.6, which is the glibc every other
# library in the image loads against. Taking the files from this
# builder would take the sid-slim image's glibc, and Debian rebuilds
# that image on its own schedule, so it is not necessarily the base's.
mkdir -p "$out$lib"
for stub in libdl.so.2 libpthread.so.0; do
	ln -sf libc.so.6 "$out$lib/$stub"
done

# Every library above must load in the image, against the base's own
# libraries, and the first run in a pod is the first point where a
# missing one shows otherwise. So the check assembles the image's tree
# and asks its own loader to resolve each library. The GPU driver and
# the compiler load only on a machine with an Intel GPU, so this is
# the only place a build without one proves them.
check=$work/check
mkdir -p "$check"
cp -a "$base/." "$check/"
cp -a "$out/." "$check/"
find "$out" -type f -name '*.so*' | while read -r file; do
	path=${file#"$out"}
	listing=$(chroot "$check" /lib64/ld-linux-x86-64.so.2 \
		--library-path /opt/openvino/lib:/usr/local/lib --list "$path")
	if printf '%s\n' "$listing" | grep -q 'not found'; then
		echo "inference-closure.sh: $path needs a library the image does not have:" >&2
		printf '%s\n' "$listing" | grep 'not found' >&2
		exit 1
	fi
done

rm -rf "$work"
