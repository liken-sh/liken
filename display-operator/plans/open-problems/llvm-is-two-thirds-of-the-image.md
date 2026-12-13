# LLVM is two thirds of the image

Open problem. The compositor image builds `FROM vulkan`, and the
`vulkan` image builds `FROM scratch`. The compositor image measured
234,346,900 bytes in the trixie build of 2026-08-16 that
"Sizes in the closure" below describes. `docker image ls` on a pulled
`weston` image gives its size today. Since [plan 16](../completed/16-the-vulkan-base-image.md)
that LLVM is in the `vulkan` base layer, where the AMD Vulkan driver
links it too, and the media browser and the idle screen share the one
copy with the compositor. So each node stores one LLVM instead of
three. The size of each image is unchanged, and this document is
about that size. `libLLVM.so.19.1` and the three libraries that
only LLVM needs are 159,444,752 of them, which is 68% of the image.
LLVM is in the closure because Debian builds mesa with llvmpipe, and
llvmpipe is the one driver in that build that no liken machine ever
runs.

[Plan 01](../completed/01-the-compositor-image.md#what-stays-and-why) calls
LLVM and gallium "the floor for a GL renderer on mesa". That is the
floor for Debian's mesa. Mesa's own build has options that Debian does
not take, and this document states what those options would drop, what
they would cost, and what nobody has measured.

## Sizes in the closure

These numbers come from a rebuild of `weston-closure.sh` in
`debian:trixie-slim` on 2026-08-16, with mesa 25.0.7-2+deb13u1,
libllvm19 1:19.1.7-3+b1, and weston 14.0.2-1. The rebuilt tree is
234,348,772 bytes, which is 1,872 bytes over the size plan 01 records
for the published image.

After that build, the bases moved to snapshots of Debian sid, and the
`weston` image began to build weston from its release.
`weston/package.toml` names the mesa and weston versions the image
holds now. Nobody has measured the closure again since that change, so
every byte count in this document is from the trixie build above.

| Bytes | File | Why it is there |
| --- | --- | --- |
| 129,673,080 | `libLLVM.so.19.1` | `libgallium` names it as `DT_NEEDED` |
| 42,565,904 | `libgallium-25.0.7-2+deb13u1.so` | `libEGL_mesa.so.0` and `dri_gbm.so` name it |
| 27,751,664 | `libz3.so.4` | `libLLVM.so.19.1` names it, and nothing else does |
| 1,799,256 | `libxml2.so.2` | `libLLVM.so.19.1` names it, and nothing else does |
| 220,752 | `libedit.so.2` | `libLLVM.so.19.1` names it, and nothing else does |

Plan 01 did not record `libz3.so.4`. Z3 is a theorem
prover. Nothing in mesa calls it. It is in the image because Debian
builds LLVM with `-DLLVM_ENABLE_Z3_SOLVER=ON`, which
`llvm-toolchain-19` sets for every architecture except sh4 whenever
`libz3-dev` is newer than 4.7.0. So the whole cost of LLVM in this
image is 159,444,752 bytes over four files: the 127 MB of
`libLLVM.so.19.1` itself plus its three private dependents.

LLVM and gallium together are 202,010,656 bytes, or 86.2% of the
image. Everything else is 32.3 MB: weston, libweston, the four modules,
glvnd, libdrm, libinput, xkbcommon, libwayland, glib, cairo, pango, and
3.4 MB of data files under `/usr/share`.

## Why LLVM is in the image

Debian's `debian/rules` for mesa 25.0.7-2+deb13u1 builds amd64 with
thirteen gallium drivers: `softpipe`, `nouveau`, `r300`, `r600`,
`virgl`, `crocus`, `i915`, `iris`, `svga`, `d3d12`, `radeonsi`, `zink`,
and `llvmpipe`. It passes `-Dllvm=enabled` and
`-Dplatforms="['x11','wayland']"`. Its own comment says why: "LLVM is
required for building r300g, radeonsi and llvmpipe drivers."

Mesa's `meson.build` at tag `mesa-26.2.0` states the same requirement
as build logic, and it names exactly which drivers force LLVM on:

    with_llvm = with_llvm \
      .enable_if(with_gallium_i915, error_message : 'i915 Gallium driver requires LLVM for vertex shaders') \
      .enable_if(with_gallium_llvmpipe, error_message : 'LLVMPipe Gallium driver requires LLVM') \
      .enable_if(with_gallium_r300 and r300_needs_draw and draw_with_llvm, error_message : 'R300 Gallium driver requires LLVM for vertex shaders on IGP parts') \
      .enable_if(with_gallium_radeonsi and amd_with_llvm, error_message : 'RadeonSI Gallium driver configured to require LLVM')

Four drivers force it: `llvmpipe`, `i915`, `r300` on integrated parts,
and `radeonsi` while `amd-use-llvm` stays at its default of `true`.
Lavapipe forces it too, and Debian builds the `swrast` Vulkan driver.
`iris` is not in that list, and neither is `crocus`. So a mesa built
for `iris` alone does not require LLVM.

The 42 MB of `libgallium` follows the same list.
`src/gallium/targets/dri/meson.build` builds one shared library named
`gallium-<version>` and links every enabled driver into it:
`driver_swrast, driver_r300, driver_r600, driver_radeonsi,
driver_nouveau, ... driver_iris, ...`. Debian ships that one file. The
names in the `dri` directory are symlinks to `libdril_dri.so`, a small
library that links it. So the
driver list sets the size of `libgallium`, and a shorter list makes a
smaller file. How much smaller is not measured here.

## What a narrow build would drop

Mesa 26.2.0 takes a driver list on the command line. `gallium-drivers`
is an array option whose choices include `iris`, `crocus`, `llvmpipe`,
`softpipe`, `radeonsi`, and twenty more. `vulkan-drivers` is a second
array, `platforms` is a third, `glx` is a combo with a `disabled`
choice, and `llvm` is a feature that accepts `disabled`.

A build configured as `-Dgallium-drivers=iris -Dvulkan-drivers=
-Dllvm=disabled -Dglx=disabled -Dplatforms=wayland` violates none of
the `enable_if` rules above. If it links, it drops 159 MB of LLVM,
Z3, libxml2 and libedit, and it drops whatever share of `libgallium`
the other twelve drivers hold. That build is the candidate. Nobody
has run it.

The three other options remove other parts of the closure.
`-Dvulkan-drivers=` drops lavapipe, which is the second reason
Debian's build needs LLVM. `-Dglx=disabled` and
`-Dplatforms=wayland` drop mesa's X11 paths, which is where
`libX11-xcb.so.1` enters the closure from `libEGL_mesa.so.0`.

## What building mesa costs

Today `weston/Dockerfile` builds weston from its release and the rest
of the closure from Debian packages at the snapshot date that
`weston/package.toml` states: `libgl1-mesa-dri`, `wayland-utils`, and
`ddcutil`, on the `vulkan` base, which installs `mesa-vulkan-drivers` and its own
`libgl1-mesa-dri`. A narrow mesa turns the closure stage into a source
build, and four costs follow from that.

LLVM is in the `vulkan` base since plan 16, because the AMD Vulkan
driver links it. A narrow mesa in the `weston` image alone therefore
leaves LLVM in the image. The `vulkan` base needs the same decision.

[`liken` milestone 95](../../../liken/plans/95-the-kernel-the-bootloaders-and-k3s-build-from-source.md) moves
the OS's vendored binaries to builds from source, with stagex images
for the build tools. It leaves the operator images out until their
builds use that toolchain. A narrow mesa would be a build of the same
kind, and it could use the same toolchain.

* **CI time.** The `weston` build spends its time on
  `apt-get install` today, plus a meson build of weston and two small
  `gcc` builds of `liken`'s own modules. A mesa build replaces the `apt-get install`, and neither its duration nor a cache strategy for it
  has been measured.
* **A mesa version to maintain.** The snapshot date already fixes
  mesa at the version in that snapshot. A source
  build replaces the mesa half of that pin with a tag this repository
  chooses, and this repository then
  has to follow mesa's security updates itself. Debian issued
  25.0.7-2+deb13u1 as an update. With a source build, this repository
  would not receive the next such update.
* **The dependency set.** Mesa needs libdrm, wayland-protocols,
  libxkbcommon and more at their build versions, and it needs Rust for
  some options. The build stage needs a list of build dependencies
  that the `apt-get install` lines do not install today.
* **Libraries from two sources in the tree.** The closure would ship
  mesa and weston from source, and both link against Debian's libdrm
  and libwayland. Whether mesa built from source loads correctly beside
  those is unverified.

## The release check runs on llvmpipe

The release starts the compositor headless on an ordinary runner with
no graphics card. `weston/smoke/weston.sh` requires four lines in the
log: `Using GL renderer`, the registration of `ivi_layout_api_v1` that
`ivi-shell` prints, the control socket that `liken-layout` reports,
and the `weston` line that names the version the Dockerfile pins as
`WESTON_VERSION`.
Plan 01 records what that run printed: `GL renderer: llvmpipe (LLVM
19.1.7)`. llvmpipe is what makes the check possible. A mesa without
llvmpipe fails that check on the first line it reads.

There are three options, and none is chosen:

* **Keep a second image that includes llvmpipe, and check that one.**
  The check then passes on bytes the fleet never runs. Plan 01 builds
  the operator image `FROM` the weston image for one stated reason:
  "the compositor that passed the check and the compositor the pod runs
  are the same set of bytes and cannot drift." This option gives that
  property up.
* **Build `softpipe` beside `iris`.** `softpipe` is a choice in
  `gallium-drivers` at 26.2.0, and it is absent from every `enable_if`
  that forces LLVM. So a build of `iris` and `softpipe` with
  `-Dllvm=disabled` keeps a software rasterizer. Mesa's `meson.build`
  treats either one as the swrast path: `with_gallium_swrast =
  with_gallium_softpipe or with_gallium_llvmpipe`. Whether weston's
  headless backend starts its GL renderer on softpipe, and how long one
  frame takes, is unverified. Softpipe is slower than llvmpipe by
  design. But the check starts the compositor and reads four lines from
  the log, so a slower rasterizer costs seconds of runner time and
  does not block the check.
* **Move the check to hardware.** The
  [other open problem](loads-that-ldd-cannot-see.md#what-it-does-not-cover)
  already asks for this for a different reason: a headless runner never
  opens the DRI driver for a real card, so a missing `iris_dri.so`
  passes every check the build runs. One machine with an Intel card
  would cover both problems. The release workflow has no such machine.
  Both open problems end at the same requirement: a release check on a
  machine with a card.

## What a narrow driver list costs in coverage

Today the image supports every card that mesa supports, and that
support costs one file. The `dri` directory holds fourteen names,
thirteen of them symlinks to `libdril_dri.so`. A build of `iris` alone
limits the image to the cards that `iris` drives.

The fleet this operator was written for is all Intel: Coffee
Lake i5 parts with Iris Plus graphics, and Alder Lake-N parts. liken's
own testbed, `liken-1`, is an N95. A machine that declares no graphics
module publishes no GPU, because a GPU with no driver is not in the
`ResourceSlice`, and no GPU claim is allocated on that machine.
Every part in the fleet is Gen9 or newer.
Mesa's `src/loader/pci_id_driver_map.h` sorts an Intel card into
`i915`, `crocus`, or `iris`: the first two have explicit chip-id
lists, and `iris` takes everything its predicate accepts, which is Gen8
and newer. So `iris` alone covers this fleet, and `crocus`, `i915`,
`radeonsi`, `r300`, `r600`, `nouveau`, `svga`, `virgl`, `d3d12` and
`zink` cover nothing in it.

liken supports more hardware than this fleet, and that part of the
question is open. liken publishes no supported-hardware list, and its image
keeps `i915`, `xe`, `radeon` and `amdgpu` so that a console works on an
ordinary machine
([milestone 32](https://github.com/liken-sh/liken/blob/main/liken/plans/completed/32-hardware-support-in-the-image.md)).
An `iris`-only compositor image would be narrower than the OS that runs
it. A machine with AMD integrated graphics would boot, publish a GPU,
and then start a compositor with no driver for the card. The image is
one artifact on ghcr.io, and every liken user pulls the same one. It
is not decided what that image must support on a machine it was not
built for.

## The next largest items after LLVM and gallium

Take LLVM, Z3, libxml2, libedit and gallium out, and 32.3 MB is left.
The next items are small, and the closure attributes each of them to a
seed. Removing one seed and recomputing the graph gives what only that
seed adds:

* **`headless-backend.so` adds 11,269,608 bytes over 28 files that
  nothing else in the closure needs.** It links cairo, pango,
  harfbuzz, freetype, fontconfig, glib, gio, libjpeg, libwebp, libpng
  and libX11. The production path never loads the headless backend.
  The release check is the only thing that does, and the check is also
  the reason plan 01 keeps one image rather than two.
* **`drm-backend.so` adds 1,848,232 bytes over 6 files**, which is
  libsystemd through libseat, libva, libva-drm, and libdisplay-info.
  That is the backend the fleet runs, and it is 0.8% of the image.
* **`wayland-info` is 55,976 bytes.** Plan 01 keeps it as the only
  diagnostic in an image with no shell. At 0.02% of the image, its
  size is no reason to remove it.

One more candidate keeps llvmpipe and still removes most of the
size. Debian's `libLLVM.so.19.1` exports the target
initialisers for X86, AArch64, AMDGPU, NVPTX, WebAssembly, RISCV,
SystemZ, Hexagon and PowerPC, measured with `nm -D`. llvmpipe on
x86_64 uses X86. Mesa's `meson.build` asks LLVM for the `native` module
when `draw-use-llvm` is on, and it asks for `all-targets` only on
darwin, or as an optional module when it builds `clc`. A private LLVM
built with `-DLLVM_TARGETS_TO_BUILD=X86` and
`-DLLVM_ENABLE_Z3_SOLVER=OFF` would drop Z3's 27.7 MB outright, plus
an unmeasured share of LLVM's 129.7 MB. Mesa would not change at all.
That trades a mesa build for an LLVM build, which is the larger of the
two, so it is a worse trade for CI time and a better one for coverage.

## What nobody has measured

* The size of `libgallium` built with `-Dgallium-drivers=iris`.
* Whether that build links and runs with `-Dllvm=disabled`,
  `-Dvulkan-drivers=`, `-Dglx=disabled` and `-Dplatforms=wayland`.
* Whether weston's headless backend starts the GL renderer on
  `softpipe`, and how long it takes to draw one frame.
* Whether mesa built from source loads beside the weston that the
  image builds and Debian's libdrm and libwayland.
* How long a mesa build adds to the release workflow, cold and cached.
* The size of `libLLVM` built for X86 alone with Z3 off.
* What the image size costs today. A node pulls it once and both images
  share every layer, and no pull time or disk figure has been recorded
  against the image's size.
