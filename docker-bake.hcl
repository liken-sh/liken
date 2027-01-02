# This file is generated from every package.toml and the Dockerfiles
# they name. Do not edit it: edit those files or the template in
# ci/templates/, then run `make workflows` at the top of the
# repository.
#
# Each image of the repository is one target here, named for the
# image. A Dockerfile that builds on another image of the repository
# names that image bare, as in FROM mpv, and the target's contexts map
# the name to the other image's target, so the consumer builds on the
# base of the same commit:
#
#   docker buildx bake media-operator-player --load
#
# builds mpv and every base under it first, from the layer cache on
# ghcr.io for each layer that did not change.
#
# A base of a pinned component builds from snapshot.debian.org and
# other upstream servers, and a consumer that built every base again
# would depend on each of those servers for each release. So a consumer
# takes a pinned base from ghcr.io when the base's image there is the
# build of the tree's recipe. `make bases` at the top of the repository
# checks each pinned base's published tag: the signature of its
# component's workflow, and the recipe label against the recipe of the
# tree. For each base that passes, it writes the image's reference and
# digest into docker-bake.override.hcl, which bake reads after this
# file and git ignores. A base with no such variable builds from the
# tree, so a commit that raises a base's revision builds the new base,
# and its consumers on it, until the base's tag is published. CI runs
# the same command in the plan job and gives each build its file.

# VERSION is the version a tracked image carries: the release tag, a
# development version, or "check" for a build that publishes nothing.
# A pinned image carries its own version from package.toml instead.
variable "VERSION" {
  default = "check"
}

# CACHE_WRITE names the one target whose layer cache this build writes
# to ghcr.io. CI sets it on main and in a run that publishes, and a
# build of a consumer never writes the cache of the bases under it.
variable "CACHE_WRITE" {
  default = ""
}

# BRANCH_CACHE names the one target whose layers a build off main
# writes to the branch cache on ghcr.io, and only a pinned base writes
# one. A base's job runs before its consumers' jobs, so a consumer on a
# branch that raises a base's revision builds the base from the layers
# that the base's job wrote, where :buildcache has none of them yet.
# The branch cache's tag is :buildcache-<version>-<revision>, the
# revision that the branch builds: two branches that build different
# revisions write different tags, and a published revision's layers
# are in :buildcache from then on. Every build reads both tags.
variable "BRANCH_CACHE" {
  default = ""
}

variable "PUBLISHED_FFMPEG" {
  default = ""
}

variable "PUBLISHED_FONTS" {
  default = ""
}

variable "PUBLISHED_MPV" {
  default = ""
}

variable "PUBLISHED_TRUST" {
  default = ""
}

variable "PUBLISHED_VAAPI" {
  default = ""
}

variable "PUBLISHED_VULKAN" {
  default = ""
}

variable "PUBLISHED_WESTON" {
  default = ""
}

# The toolchains target maps the bare name of each build image in
# toolchains/images.toml to its reference and digest. No image builds
# from it, and it is in no group. A bake file beside a Dockerfile whose
# image is never published adds its target with
# inherits = ["toolchains"], so that Dockerfile names its outside
# images bare too, and a bump of images.toml reaches it.
target "toolchains" {
  contexts = {
    "buildkit" = "docker-image://moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c"
    "buildkit-syft-scanner" = "docker-image://docker/buildkit-syft-scanner:1.13.0@sha256:a190379321cf51fba8c284a1834555b55e7bf58d577d574db23370461defc430"
    "buildroot" = "docker-image://registry.gitlab.com/buildroot.org/buildroot/base:20250218.2110@sha256:340aa0de68e8e13e4eca70a00aaf94ec68d3a3891c28f3e7495d844829a8c958"
    "cosign" = "docker-image://ghcr.io/sigstore/cosign/cosign:v3.1.7@sha256:14c59b6bf8c81a92558aef3628978860e0ca4997797cff8d1bb363d61266134d"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "grype" = "docker-image://anchore/grype:v0.124.0@sha256:4a04a5aa499cf7b31034a7a64adc098d642ab35b76535db878503dfacf8e9a77"
    "oras" = "docker-image://ghcr.io/oras-project/oras:v1.5.0@sha256:c5ae490bc6a3a095a6400107134433414bce6bf7f95610eaff1b82d8c935d4d4"
    "python" = "docker-image://python:3.14.11-slim-trixie@sha256:6d1ef73b35eb9aa9e2e268517bc82e2e8ec7a74dbac397b46c70b020331084d0"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "syft" = "docker-image://anchore/syft:v1.58.0@sha256:1be4f32a53fdf0e20751603b88a26853044648089a017cc5cad7f5778a9fda03"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
}

group "default" {
  targets = [
    "trust",
    "indi",
    "indi-simulators",
    "indi-phd2",
    "indi-open",
    "indi-zwo",
    "indi-qhy",
    "indi-playerone",
    "indi-svbony",
    "indi-atik",
    "indi-fli",
    "indi-sbig",
    "indi-mi",
    "indi-qsi",
    "indi-apogee",
    "indi-astroasis",
    "indi-gphoto",
    "indi-touptek",
    "sky",
    "vulkan",
    "weston",
    "observatory-operator",
    "observatory-operator-cli",
    "plate-solver",
    "astrophotography-operator",
    "astrophotography-operator-frames",
    "audio-operator",
    "audio-operator-cli",
    "bluetooth-operator",
    "bluetooth-bondfetch",
    "bluetoothd",
    "bluetooth-operator-cli",
    "vaapi",
    "ffmpeg",
    "display-operator",
    "display-capture",
    "display-api",
    "display-operator-cli",
    "equipment-operator",
    "firmware-operator",
    "firmware-operator-scan",
    "fonts",
    "git-csi-driver",
    "htdemucs-6s",
    "mqtt-operator",
    "sqlite-operator",
    "sqlite-operator-cli",
    "library-operator",
    "library-operator-programs",
    "library-operator-ffmpeg",
    "library-operator-media-browser",
    "library-operator-appearances",
    "library-operator-titles",
    "library-operator-cli",
    "mpv",
    "media-operator",
    "media-operator-sidecar",
    "media-operator-player",
    "media-operator-idle",
    "media-operator-display",
    "media-operator-api",
    "media-operator-capabilities",
    "media-operator-cli",
    "midi-operator",
    "midi-operator-click",
    "midi-operator-drums",
    "midi-operator-bass",
    "midi-operator-file-player",
    "people-operator",
    "per-node-csi-driver",
    "studio-operator",
    "recording-operator",
    "recording-operator-recorder",
    "recording-operator-splitter",
    "recording-operator-screen",
    "recording-operator-control",
    "star-catalog-small",
    "star-catalog-standard",
    "star-catalog-full",
    "theater-operator",
  ]
}

target "trust" {
  description = "Mozilla's CA bundle, in the form curl publishes it, at the path where OpenSSL, GnuTLS, libcurl, and Go read it."
  context    = "trust"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
  }
  args = {
    VERSION = "20261203"
  }
  tags       = ["ghcr.io/liken-sh/trust:20261203-3"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/trust:buildcache", "type=registry,ref=ghcr.io/liken-sh/trust:buildcache-20261203-3"]
  cache-to = concat(
    CACHE_WRITE == "trust" ? ["type=registry,ref=ghcr.io/liken-sh/trust:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "trust" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/trust:buildcache-20261203-3,mode=max,ignore-error=true"] : [],
  )
}

target "indi" {
  description = "indiserver, socat, and every program in indi-bin: the core INDI drivers, simulators, and tools."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi" ? ["type=registry,ref=ghcr.io/liken-sh/indi:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-simulators" {
  description = "The GSC star catalog and the gsc program, which the INDI CCD and guide simulators read to draw stars."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-simulators"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-simulators:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-simulators:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-simulators:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-simulators" ? ["type=registry,ref=ghcr.io/liken-sh/indi-simulators:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-simulators" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-simulators:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-phd2" {
  description = "PHD2, the guider, as a client of an INDI server."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-phd2"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-phd2:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-phd2:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-phd2:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-phd2" ? ["type=registry,ref=ghcr.io/liken-sh/indi-phd2:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-phd2" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-phd2:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-open" {
  description = "The third-party INDI drivers that link no vendor SDK."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-open"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-open:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-open:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-open:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-open" ? ["type=registry,ref=ghcr.io/liken-sh/indi-open:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-open" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-open:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-zwo" {
  description = "INDI drivers for ZWO cameras, EFW filter wheels, EAF focusers, the CAA rotator, and the USB-to-ST4 adapter."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-zwo"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-zwo:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-zwo:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-zwo:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-zwo" ? ["type=registry,ref=ghcr.io/liken-sh/indi-zwo:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-zwo" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-zwo:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-qhy" {
  description = "INDI drivers for QHY cameras."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-qhy"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-qhy:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-qhy:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-qhy:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-qhy" ? ["type=registry,ref=ghcr.io/liken-sh/indi-qhy:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-qhy" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-qhy:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-playerone" {
  description = "INDI drivers for Player One cameras and the Player One filter wheel."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-playerone"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-playerone:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-playerone:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-playerone:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-playerone" ? ["type=registry,ref=ghcr.io/liken-sh/indi-playerone:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-playerone" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-playerone:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-svbony" {
  description = "INDI drivers for SVBony cameras on SVBony's own SDK."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-svbony"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-svbony:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-svbony:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-svbony:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-svbony" ? ["type=registry,ref=ghcr.io/liken-sh/indi-svbony:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-svbony" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-svbony:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-atik" {
  description = "INDI drivers for Atik cameras and filter wheels."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-atik"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-atik:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-atik:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-atik:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-atik" ? ["type=registry,ref=ghcr.io/liken-sh/indi-atik:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-atik" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-atik:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-fli" {
  description = "INDI drivers for Finger Lakes Instrumentation cameras, focusers, and filter wheels, and the Kepler cameras."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-fli"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-fli:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-fli:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-fli:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-fli" ? ["type=registry,ref=ghcr.io/liken-sh/indi-fli:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-fli" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-fli:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-sbig" {
  description = "INDI drivers for SBIG cameras."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-sbig"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-sbig:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-sbig:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-sbig:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-sbig" ? ["type=registry,ref=ghcr.io/liken-sh/indi-sbig:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-sbig" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-sbig:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-mi" {
  description = "INDI drivers for Moravian Instruments cameras and filter wheels."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-mi"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-mi:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-mi:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-mi:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-mi" ? ["type=registry,ref=ghcr.io/liken-sh/indi-mi:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-mi" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-mi:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-qsi" {
  description = "INDI drivers for Quantum Scientific Imaging cameras."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-qsi"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-qsi:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-qsi:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-qsi:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-qsi" ? ["type=registry,ref=ghcr.io/liken-sh/indi-qsi:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-qsi" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-qsi:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-apogee" {
  description = "INDI drivers for Apogee cameras and filter wheels."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-apogee"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-apogee:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-apogee:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-apogee:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-apogee" ? ["type=registry,ref=ghcr.io/liken-sh/indi-apogee:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-apogee" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-apogee:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-astroasis" {
  description = "INDI drivers for the Astroasis Oasis focuser and filter wheel."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-astroasis"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-astroasis:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-astroasis:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-astroasis:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-astroasis" ? ["type=registry,ref=ghcr.io/liken-sh/indi-astroasis:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-astroasis" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-astroasis:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-gphoto" {
  description = "INDI drivers for Canon, Nikon, Sony, Fuji, and Pentax cameras through gphoto2."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-gphoto"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-gphoto:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-gphoto:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-gphoto:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-gphoto" ? ["type=registry,ref=ghcr.io/liken-sh/indi-gphoto:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-gphoto" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-gphoto:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "indi-touptek" {
  description = "INDI drivers for the eleven camera brands that use the ToupTek SDK, including ToupTek, Altair, Omegon, and SVBony."
  context    = "indi"
  dockerfile = "Dockerfile"
  target     = "indi-touptek"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "ubuntu" = "docker-image://ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
  }
  args = {
    VERSION = "20270101"
  }
  tags       = ["ghcr.io/liken-sh/indi-touptek:20270101-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/indi-touptek:buildcache", "type=registry,ref=ghcr.io/liken-sh/indi-touptek:buildcache-20270101-1"]
  cache-to = concat(
    CACHE_WRITE == "indi-touptek" ? ["type=registry,ref=ghcr.io/liken-sh/indi-touptek:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "indi-touptek" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/indi-touptek:buildcache-20270101-1,mode=max,ignore-error=true"] : [],
  )
}

target "sky" {
  description = "sky, which answers questions about positions and times in the sky on a Unix socket, for a sidecar."
  context    = "celestial/sky"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/sky:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/sky:buildcache"]
  cache-to   = CACHE_WRITE == "sky" ? ["type=registry,ref=ghcr.io/liken-sh/sky:buildcache,mode=max,ignore-error=true"] : []
}

target "vulkan" {
  description = "The Vulkan loader, the Intel and AMD Vulkan drivers, and the Wayland client libraries, on scratch."
  context    = "vulkan"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
  }
  args = {
    VERSION = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/vulkan:20261226-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/vulkan:buildcache", "type=registry,ref=ghcr.io/liken-sh/vulkan:buildcache-20261226-1"]
  cache-to = concat(
    CACHE_WRITE == "vulkan" ? ["type=registry,ref=ghcr.io/liken-sh/vulkan:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "vulkan" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/vulkan:buildcache-20261226-1,mode=max,ignore-error=true"] : [],
  )
}

target "weston" {
  description = "The Weston compositor on the vulkan image, with liken's hotplug shim and its ivi-shell layout controller."
  context    = "weston"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/weston:20261226-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/weston:buildcache", "type=registry,ref=ghcr.io/liken-sh/weston:buildcache-20261226-1"]
  cache-to = concat(
    CACHE_WRITE == "weston" ? ["type=registry,ref=ghcr.io/liken-sh/weston:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "weston" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/weston:buildcache-20261226-1,mode=max,ignore-error=true"] : [],
  )
}

target "observatory-operator" {
  description = "observatory-operator, which runs an observatory's mount, cameras, and other INDI equipment on the cluster."
  context    = "observatory-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "sky" = "celestial/sky"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/observatory-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/observatory-operator:buildcache"]
  cache-to   = CACHE_WRITE == "observatory-operator" ? ["type=registry,ref=ghcr.io/liken-sh/observatory-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "observatory-operator-cli" {
  description = "kubectl-liken-observatory, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "observatory-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "sky" = "celestial/sky"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/observatory-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/observatory-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "observatory-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/observatory-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "plate-solver" {
  description = "plate-solver, which finds the stars of a frame and where it points, on a Unix socket, for a sidecar."
  context    = "celestial/plate-solver"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/plate-solver:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/plate-solver:buildcache"]
  cache-to   = CACHE_WRITE == "plate-solver" ? ["type=registry,ref=ghcr.io/liken-sh/plate-solver:buildcache,mode=max,ignore-error=true"] : []
}

target "astrophotography-operator" {
  description = "astrophotography-operator, which takes the pictures you ask for on a telescope that observatory-operator runs."
  context    = "astrophotography-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "observatory" = "observatory-operator"
    "sky" = "celestial/sky"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/astrophotography-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/astrophotography-operator:buildcache"]
  cache-to   = CACHE_WRITE == "astrophotography-operator" ? ["type=registry,ref=ghcr.io/liken-sh/astrophotography-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "astrophotography-operator-frames" {
  description = "The program of astrophotography-operator's outbox and solver pods, which lists the frames of an outbox and asks plate-solver about them."
  context    = "astrophotography-operator"
  dockerfile = "Dockerfile.frames"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "plate-solver" = "celestial/plate-solver"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/astrophotography-operator-frames:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/astrophotography-operator-frames:buildcache"]
  cache-to   = CACHE_WRITE == "astrophotography-operator-frames" ? ["type=registry,ref=ghcr.io/liken-sh/astrophotography-operator-frames:buildcache,mode=max,ignore-error=true"] : []
}

target "audio-operator" {
  description = "audio-operator and the PipeWire and WirePlumber daemons that its pod runs to play and record sound on a machine."
  context    = "audio-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
    SNAPSHOT = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/audio-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/audio-operator:buildcache"]
  cache-to   = CACHE_WRITE == "audio-operator" ? ["type=registry,ref=ghcr.io/liken-sh/audio-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "audio-operator-cli" {
  description = "kubectl-liken-audio, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "audio-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/audio-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/audio-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "audio-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/audio-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "bluetooth-operator" {
  description = "bluetooth-operator, which pairs Bluetooth controllers and remotes and gives each one to one pod."
  context    = "bluetooth-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/bluetooth-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/bluetooth-operator:buildcache"]
  cache-to   = CACHE_WRITE == "bluetooth-operator" ? ["type=registry,ref=ghcr.io/liken-sh/bluetooth-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "bluetooth-bondfetch" {
  description = "The init container that restores a Bluetooth adapter's bonds from its Secret before bluetoothd starts."
  context    = "bluetooth-operator"
  dockerfile = "bondfetch/Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/bluetooth-bondfetch:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/bluetooth-bondfetch:buildcache"]
  cache-to   = CACHE_WRITE == "bluetooth-bondfetch" ? ["type=registry,ref=ghcr.io/liken-sh/bluetooth-bondfetch:buildcache,mode=max,ignore-error=true"] : []
}

target "bluetoothd" {
  description = "BlueZ's bluetoothd, dbus-daemon, and btmon as static programs, with the entrypoints that bluetooth-operator's pod runs."
  context    = "bluetooth-operator"
  dockerfile = "bluetoothd/Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "buildroot" = "docker-image://registry.gitlab.com/buildroot.org/buildroot/base:20250218.2110@sha256:340aa0de68e8e13e4eca70a00aaf94ec68d3a3891c28f3e7495d844829a8c958"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "manifest" = "toolchains/manifest"
    "notices" = "notices"
    "userland" = "liken/userland"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/bluetoothd:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/bluetoothd:buildcache"]
  cache-to   = CACHE_WRITE == "bluetoothd" ? ["type=registry,ref=ghcr.io/liken-sh/bluetoothd:buildcache,mode=max,ignore-error=true"] : []
}

target "bluetooth-operator-cli" {
  description = "kubectl-liken-bluetooth, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "bluetooth-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/bluetooth-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/bluetooth-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "bluetooth-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/bluetooth-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "vaapi" {
  description = "The VA-API loader, Intel's media driver, and Mesa's VA driver on the vulkan image, for programs that decode video on the GPU."
  context    = "vaapi"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/vaapi:20261226-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/vaapi:buildcache", "type=registry,ref=ghcr.io/liken-sh/vaapi:buildcache-20261226-1"]
  cache-to = concat(
    CACHE_WRITE == "vaapi" ? ["type=registry,ref=ghcr.io/liken-sh/vaapi:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "vaapi" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/vaapi:buildcache-20261226-1,mode=max,ignore-error=true"] : [],
  )
}

target "ffmpeg" {
  description = "Debian's ffmpeg and ffprobe on the vaapi image, with every library they load."
  context    = "ffmpeg"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "vaapi" = PUBLISHED_VAAPI != "" ? "docker-image://${PUBLISHED_VAAPI}" : "target:vaapi"
  }
  args = {
    VERSION = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/ffmpeg:20261226-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/ffmpeg:buildcache", "type=registry,ref=ghcr.io/liken-sh/ffmpeg:buildcache-20261226-1"]
  cache-to = concat(
    CACHE_WRITE == "ffmpeg" ? ["type=registry,ref=ghcr.io/liken-sh/ffmpeg:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "ffmpeg" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/ffmpeg:buildcache-20261226-1,mode=max,ignore-error=true"] : [],
  )
}

target "display-operator" {
  description = "display-operator on the weston image, for the DaemonSet that runs the compositor on each machine with a monitor."
  context    = "display-operator"
  dockerfile = "Dockerfile"
  target     = "display-operator"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
    "weston" = PUBLISHED_WESTON != "" ? "docker-image://${PUBLISHED_WESTON}" : "target:weston"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/display-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/display-operator:buildcache"]
  cache-to   = CACHE_WRITE == "display-operator" ? ["type=registry,ref=ghcr.io/liken-sh/display-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "display-capture" {
  description = "display-capture on the ffmpeg image, for the container that captures a Display's screenshots, clips, and streams."
  context    = "display-operator/capture"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "metricsport" = "kubernetes/metricsport"
    "notices" = "notices"
    "podtls" = "kubernetes/podtls"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/display-capture:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/display-capture:buildcache"]
  cache-to   = CACHE_WRITE == "display-capture" ? ["type=registry,ref=ghcr.io/liken-sh/display-capture:buildcache,mode=max,ignore-error=true"] : []
}

target "display-api" {
  description = "display-operator's program alone, for the display-api Deployment that serves the captures over HTTP."
  context    = "display-operator"
  dockerfile = "Dockerfile"
  target     = "display-api"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/display-api:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/display-api:buildcache"]
  cache-to   = CACHE_WRITE == "display-api" ? ["type=registry,ref=ghcr.io/liken-sh/display-api:buildcache,mode=max,ignore-error=true"] : []
}

target "display-operator-cli" {
  description = "kubectl-liken-display, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "display-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/display-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/display-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "display-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/display-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "equipment-operator" {
  description = "equipment-operator, which controls a TV over HDMI-CEC and an A/V receiver over the network."
  context    = "equipment-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/equipment-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/equipment-operator:buildcache"]
  cache-to   = CACHE_WRITE == "equipment-operator" ? ["type=registry,ref=ghcr.io/liken-sh/equipment-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "firmware-operator" {
  description = "firmware-operator, which uploads firmware to the USB devices that hold none, finds firmware updates, and applies the ones you approve."
  context    = "firmware-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/firmware-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/firmware-operator:buildcache"]
  cache-to   = CACHE_WRITE == "firmware-operator" ? ["type=registry,ref=ghcr.io/liken-sh/firmware-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "firmware-operator-scan" {
  description = "fwupd and the scan program that firmware-operator runs on a machine to find, rehearse, and apply firmware updates."
  context    = "firmware-operator"
  dockerfile = "scan/Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
    SNAPSHOT = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/firmware-operator-scan:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/firmware-operator-scan:buildcache"]
  cache-to   = CACHE_WRITE == "firmware-operator-scan" ? ["type=registry,ref=ghcr.io/liken-sh/firmware-operator-scan:buildcache,mode=max,ignore-error=true"] : []
}

target "fonts" {
  description = "A Noto font for every script, Noto Sans CJK, Noto Color Emoji, and GNU Unifont, for an image that draws text."
  context    = "fonts"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = "20261201"
  }
  tags       = ["ghcr.io/liken-sh/fonts:20261201-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/fonts:buildcache", "type=registry,ref=ghcr.io/liken-sh/fonts:buildcache-20261201-1"]
  cache-to = concat(
    CACHE_WRITE == "fonts" ? ["type=registry,ref=ghcr.io/liken-sh/fonts:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "fonts" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/fonts:buildcache-20261201-1,mode=max,ignore-error=true"] : [],
  )
}

target "git-csi-driver" {
  description = "git-csi-driver, which mounts a git repository as a Kubernetes volume, with the git and ssh that it runs."
  context    = "git-csi-driver"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
    SNAPSHOT = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/git-csi-driver:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/git-csi-driver:buildcache"]
  cache-to   = CACHE_WRITE == "git-csi-driver" ? ["type=registry,ref=ghcr.io/liken-sh/git-csi-driver:buildcache,mode=max,ignore-error=true"] : []
}

target "htdemucs-6s" {
  description = "The weights of htdemucs_6s in ONNX form, which split a song into drums, bass, vocals, guitar, piano, and the rest. Data only. Model by Meta's Demucs project, converted by StemSplitio."
  context    = "htdemucs"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
    "python" = "docker-image://python:3.14.11-slim-trixie@sha256:6d1ef73b35eb9aa9e2e268517bc82e2e8ec7a74dbac397b46c70b020331084d0"
  }
  args = {
    VERSION = "6s.20260521"
  }
  tags       = ["ghcr.io/liken-sh/htdemucs-6s:6s.20260521-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/htdemucs-6s:buildcache", "type=registry,ref=ghcr.io/liken-sh/htdemucs-6s:buildcache-6s.20260521-1"]
  cache-to = concat(
    CACHE_WRITE == "htdemucs-6s" ? ["type=registry,ref=ghcr.io/liken-sh/htdemucs-6s:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "htdemucs-6s" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/htdemucs-6s:buildcache-6s.20260521-1,mode=max,ignore-error=true"] : [],
  )
}

target "mqtt-operator" {
  description = "mqtt-operator, which runs the MQTT brokers of a cluster and signs the certificates of their clients."
  context    = "mqtt-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/mqtt-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/mqtt-operator:buildcache"]
  cache-to   = CACHE_WRITE == "mqtt-operator" ? ["type=registry,ref=ghcr.io/liken-sh/mqtt-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "sqlite-operator" {
  description = "sqlite-operator, which keeps a replicated SQLite database on the nodes of a cluster and mounts it into pods."
  context    = "sqlite-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/sqlite-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/sqlite-operator:buildcache"]
  cache-to   = CACHE_WRITE == "sqlite-operator" ? ["type=registry,ref=ghcr.io/liken-sh/sqlite-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "sqlite-operator-cli" {
  description = "kubectl-liken-sqlite, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "sqlite-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/sqlite-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/sqlite-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "sqlite-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/sqlite-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator" {
  description = "library-operator, which keeps a catalog of films and series and puts a media browser on every screen."
  context    = "library-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
    "sqlite" = "sqlite-operator"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-programs" {
  description = "The programs of the pods that library-operator creates, such as the one that keeps the watch history and a Jellyfin server in step."
  context    = "library-operator/programs"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "container" = "library-operator/container"
    "mqtt-client" = "mqtt-client"
    "nfo" = "library-operator/nfo"
    "notices" = "notices"
    "progress" = "library-operator/progress"
    "progress-clock" = "progress-clock"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "sqlite-client" = "sqlite-operator/client"
    "toolchains" = "toolchains"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
    "volume" = "library-operator/volume"
    "work" = "library-operator/work"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-programs:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-programs:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-programs" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-programs:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-ffmpeg" {
  description = "library-operator's pod program and its trickplay worker on the ffmpeg image, for the Jobs that probe a media file and make its trickplay images."
  context    = "library-operator"
  dockerfile = "Dockerfile.ffmpeg"
  platforms  = ["linux/amd64"]
  contexts = {
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "sqlite" = "sqlite-operator"
    "toolchains" = "toolchains"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-ffmpeg:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-ffmpeg:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-ffmpeg" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-ffmpeg:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-media-browser" {
  description = "The media browser, which shows a namespace's catalog on a Player's screen and starts playback, on the vulkan image."
  context    = "library-operator/media-browser"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "media-screen" = "media-screen"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "progress" = "library-operator/progress"
    "progress-clock" = "progress-clock"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-media-browser:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-media-browser:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-media-browser" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-media-browser:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-appearances" {
  description = "The appearances tool, OpenVINO, and two face models on the ffmpeg image, for the Job that finds credited people in keyframes."
  context    = "library-operator"
  dockerfile = "Dockerfile.appearances"
  platforms  = ["linux/amd64"]
  contexts = {
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "oras" = "docker-image://ghcr.io/oras-project/oras:v1.5.0@sha256:c5ae490bc6a3a095a6400107134433414bce6bf7f95610eaff1b82d8c935d4d4"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-appearances:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-appearances:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-appearances" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-appearances:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-titles" {
  description = "The titles tool, OpenVINO, and two text models on the ffmpeg image, for the Job that reads the text at the end of each video."
  context    = "library-operator"
  dockerfile = "Dockerfile.titles"
  platforms  = ["linux/amd64"]
  contexts = {
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "manifest" = "toolchains/manifest"
    "mqtt" = "mqtt-operator"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "oras" = "docker-image://ghcr.io/oras-project/oras:v1.5.0@sha256:c5ae490bc6a3a095a6400107134433414bce6bf7f95610eaff1b82d8c935d4d4"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "sqlite" = "sqlite-operator"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-titles:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-titles:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-titles" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-titles:buildcache,mode=max,ignore-error=true"] : []
}

target "library-operator-cli" {
  description = "kubectl-liken-library, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "library-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
    "sqlite" = "sqlite-operator"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/library-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/library-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "library-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/library-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "mpv" {
  description = "mpv, built from its release, on the ffmpeg image, with every library and data file it opens by name."
  context    = "mpv"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
  }
  args = {
    VERSION = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/mpv:20261226-1"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/mpv:buildcache", "type=registry,ref=ghcr.io/liken-sh/mpv:buildcache-20261226-1"]
  cache-to = concat(
    CACHE_WRITE == "mpv" ? ["type=registry,ref=ghcr.io/liken-sh/mpv:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "mpv" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/mpv:buildcache-20261226-1,mode=max,ignore-error=true"] : [],
  )
}

target "media-operator" {
  description = "media-operator, which plays media on a machine's screens and speakers."
  context    = "media-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-sidecar" {
  description = "The programs that media-operator runs beside mpv and for each Remote."
  context    = "media-operator"
  dockerfile = "Dockerfile.sidecar"
  platforms  = ["linux/amd64"]
  contexts = {
    "evdev" = "evdev"
    "kubernetes" = "kubernetes"
    "media-screen" = "media-screen"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "progress-clock" = "progress-clock"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-sidecar:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-sidecar:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-sidecar" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-sidecar:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-player" {
  description = "mpv, the brand's fonts, and the program that builds mpv's arguments, for the pod that plays a film on a Player's screen."
  context    = "media-operator"
  dockerfile = "Dockerfile.player"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "mpv" = PUBLISHED_MPV != "" ? "docker-image://${PUBLISHED_MPV}" : "target:mpv"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-player:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-player:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-player" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-player:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-idle" {
  description = "The idle screen that a Player shows while nothing plays, on the vulkan image."
  context    = "media-operator"
  dockerfile = "Dockerfile.screen"
  target     = "idle"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "media-screen" = "media-screen"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-idle:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-idle:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-idle" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-idle:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-display" {
  description = "The display that media-operator draws over a playing film, with the scrubber, the clock, the track panels, and what plays next, on the vulkan image."
  context    = "media-operator"
  dockerfile = "Dockerfile.screen"
  target     = "display"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "media-screen" = "media-screen"
    "mqtt-client" = "mqtt-client"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-display:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-display:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-display" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-display:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-api" {
  description = "media-operator's HTTP API on the ffmpeg image, which captures a Player's screen and sound."
  context    = "media-operator"
  dockerfile = "Dockerfile.api"
  platforms  = ["linux/amd64"]
  contexts = {
    "ffmpeg" = PUBLISHED_FFMPEG != "" ? "docker-image://${PUBLISHED_FFMPEG}" : "target:ffmpeg"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-api:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-api:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-api" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-api:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-capabilities" {
  description = "The agent that asks each render node's driver through libva what it decodes, encodes, and scales, on the vaapi image."
  context    = "media-operator"
  dockerfile = "Dockerfile.capabilities"
  platforms  = ["linux/amd64"]
  contexts = {
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
    "vaapi" = PUBLISHED_VAAPI != "" ? "docker-image://${PUBLISHED_VAAPI}" : "target:vaapi"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-capabilities:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-capabilities:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-capabilities" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-capabilities:buildcache,mode=max,ignore-error=true"] : []
}

target "media-operator-cli" {
  description = "kubectl-liken-media, the kubectl plugin that the liken toolkit pulls from this image."
  context    = "media-operator"
  dockerfile = "Dockerfile.cli"
  platforms  = ["linux/amd64"]
  contexts = {
    "distroless" = "docker-image://gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "mqtt" = "mqtt-operator"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/media-operator-cli:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/media-operator-cli:buildcache"]
  cache-to   = CACHE_WRITE == "media-operator-cli" ? ["type=registry,ref=ghcr.io/liken-sh/media-operator-cli:buildcache,mode=max,ignore-error=true"] : []
}

target "midi-operator" {
  description = "midi-operator, which connects MIDI instruments through the kernel's ALSA sequencer."
  context    = "midi-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/midi-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/midi-operator:buildcache"]
  cache-to   = CACHE_WRITE == "midi-operator" ? ["type=registry,ref=ghcr.io/liken-sh/midi-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "midi-operator-click" {
  description = "The click of midi-operator, a sequencer that plays a wood block on each beat of a MIDI clock."
  context    = "midi-operator"
  dockerfile = "Dockerfile.sequencers"
  target     = "click"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/midi-operator-click:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/midi-operator-click:buildcache"]
  cache-to   = CACHE_WRITE == "midi-operator-click" ? ["type=registry,ref=ghcr.io/liken-sh/midi-operator-click:buildcache,mode=max,ignore-error=true"] : []
}

target "midi-operator-drums" {
  description = "The drums of midi-operator, a sequencer that plays drum patterns and their forms on a MIDI clock."
  context    = "midi-operator"
  dockerfile = "Dockerfile.sequencers"
  target     = "drums"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/midi-operator-drums:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/midi-operator-drums:buildcache"]
  cache-to   = CACHE_WRITE == "midi-operator-drums" ? ["type=registry,ref=ghcr.io/liken-sh/midi-operator-drums:buildcache,mode=max,ignore-error=true"] : []
}

target "midi-operator-bass" {
  description = "The bass of midi-operator, a sequencer that follows the chords of a keyboard on a MIDI clock."
  context    = "midi-operator"
  dockerfile = "Dockerfile.sequencers"
  target     = "bass"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/midi-operator-bass:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/midi-operator-bass:buildcache"]
  cache-to   = CACHE_WRITE == "midi-operator-bass" ? ["type=registry,ref=ghcr.io/liken-sh/midi-operator-bass:buildcache,mode=max,ignore-error=true"] : []
}

target "midi-operator-file-player" {
  description = "The file player of midi-operator, a sequencer that plays any MIDI file on a MIDI clock."
  context    = "midi-operator"
  dockerfile = "Dockerfile.sequencers"
  target     = "file-player"
  platforms  = ["linux/amd64"]
  contexts = {
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/midi-operator-file-player:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/midi-operator-file-player:buildcache"]
  cache-to   = CACHE_WRITE == "midi-operator-file-player" ? ["type=registry,ref=ghcr.io/liken-sh/midi-operator-file-player:buildcache,mode=max,ignore-error=true"] : []
}

target "people-operator" {
  description = "people-operator, which keeps the Person objects of a cluster and decodes their pictures."
  context    = "people-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "trust" = PUBLISHED_TRUST != "" ? "docker-image://${PUBLISHED_TRUST}" : "target:trust"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/people-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/people-operator:buildcache"]
  cache-to   = CACHE_WRITE == "people-operator" ? ["type=registry,ref=ghcr.io/liken-sh/people-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "per-node-csi-driver" {
  description = "per-node-csi-driver, which gives a pod a directory on the node it runs on."
  context    = "per-node-csi-driver"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/per-node-csi-driver:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/per-node-csi-driver:buildcache"]
  cache-to   = CACHE_WRITE == "per-node-csi-driver" ? ["type=registry,ref=ghcr.io/liken-sh/per-node-csi-driver:buildcache,mode=max,ignore-error=true"] : []
}

target "studio-operator" {
  description = "studio-operator, which keeps the wiring of a recording studio and reads its mixers."
  context    = "studio-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/studio-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/studio-operator:buildcache"]
  cache-to   = CACHE_WRITE == "studio-operator" ? ["type=registry,ref=ghcr.io/liken-sh/studio-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "recording-operator" {
  description = "recording-operator, which records the sessions of a studio and archives them."
  context    = "recording-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
    "studio-operator" = "studio-operator"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/recording-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/recording-operator:buildcache"]
  cache-to   = CACHE_WRITE == "recording-operator" ? ["type=registry,ref=ghcr.io/liken-sh/recording-operator:buildcache,mode=max,ignore-error=true"] : []
}

target "recording-operator-recorder" {
  description = "recorder, which saves each channel of an audio interface to its own file, moves the files to an archive, and finds the pitch and the chords of what people play."
  context    = "recording-operator/recorder"
  dockerfile = "Dockerfile"
  target     = "recorder"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "chord" = "midi-operator/chord"
    "chord-ear" = "recording-operator/chord-ear"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "hearing" = "recording-operator/hearing"
    "notices" = "notices"
    "playback" = "recording-operator/playback"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
    SNAPSHOT = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/recording-operator-recorder:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/recording-operator-recorder:buildcache"]
  cache-to   = CACHE_WRITE == "recording-operator-recorder" ? ["type=registry,ref=ghcr.io/liken-sh/recording-operator-recorder:buildcache,mode=max,ignore-error=true"] : []
}

target "recording-operator-splitter" {
  description = "splitter, which takes a singer or an instrument out of a song while it plays."
  context    = "recording-operator/splitter"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "builder" = "vulkan"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
    "notices" = "notices"
    "playback" = "recording-operator/playback"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
    SNAPSHOT = "20261226"
  }
  tags       = ["ghcr.io/liken-sh/recording-operator-splitter:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/recording-operator-splitter:buildcache"]
  cache-to   = CACHE_WRITE == "recording-operator-splitter" ? ["type=registry,ref=ghcr.io/liken-sh/recording-operator-splitter:buildcache,mode=max,ignore-error=true"] : []
}

target "recording-operator-screen" {
  description = "studio-screen, which shows on a monitor whether a studio is being recorded, with a level meter for each track."
  context    = "recording-operator/screen"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "brand" = "brand"
    "fonts" = PUBLISHED_FONTS != "" ? "docker-image://${PUBLISHED_FONTS}" : "target:fonts"
    "notices" = "notices"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "screen-contract" = "recording-operator/screen-contract"
    "toolchains" = "toolchains"
    "vulkan" = PUBLISHED_VULKAN != "" ? "docker-image://${PUBLISHED_VULKAN}" : "target:vulkan"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/recording-operator-screen:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/recording-operator-screen:buildcache"]
  cache-to   = CACHE_WRITE == "recording-operator-screen" ? ["type=registry,ref=ghcr.io/liken-sh/recording-operator-screen:buildcache,mode=max,ignore-error=true"] : []
}

target "recording-operator-control" {
  description = "studio-control, which reads the keyboard of a studio, says what its screen shows, and starts and stops its MIDI clock."
  context    = "recording-operator/control"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "chord" = "midi-operator/chord"
    "evdev" = "evdev"
    "notices" = "notices"
    "recording" = "recording-operator/recording"
    "rust" = "docker-image://rust:1.100.1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f"
    "screen-contract" = "recording-operator/screen-contract"
    "toolchains" = "toolchains"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/recording-operator-control:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/recording-operator-control:buildcache"]
  cache-to   = CACHE_WRITE == "recording-operator-control" ? ["type=registry,ref=ghcr.io/liken-sh/recording-operator-control:buildcache,mode=max,ignore-error=true"] : []
}

target "star-catalog-small" {
  description = "A Gaia DR4 star catalog of 276 MB for celestial-solver, for fields of a degree or more. Data only. Not for commercial use. Credit: ESA, Gaia DPAC. Credit: ESA."
  context    = "celestial/star-catalog"
  dockerfile = "Dockerfile"
  target     = "small"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
  }
  args = {
    VERSION = "gaia_dr4.20261209"
  }
  tags       = ["ghcr.io/liken-sh/star-catalog-small:gaia_dr4.20261209-2"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/star-catalog-small:buildcache", "type=registry,ref=ghcr.io/liken-sh/star-catalog-small:buildcache-gaia_dr4.20261209-2"]
  cache-to = concat(
    CACHE_WRITE == "star-catalog-small" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-small:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "star-catalog-small" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-small:buildcache-gaia_dr4.20261209-2,mode=max,ignore-error=true"] : [],
  )
}

target "star-catalog-standard" {
  description = "A Gaia DR4 star catalog of 2.2 GB for celestial-solver, for fields of 20 arcminutes or more. Data only. Not for commercial use. Credit: ESA, Gaia DPAC. Credit: ESA."
  context    = "celestial/star-catalog"
  dockerfile = "Dockerfile"
  target     = "standard"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
  }
  args = {
    VERSION = "gaia_dr4.20261209"
  }
  tags       = ["ghcr.io/liken-sh/star-catalog-standard:gaia_dr4.20261209-2"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/star-catalog-standard:buildcache", "type=registry,ref=ghcr.io/liken-sh/star-catalog-standard:buildcache-gaia_dr4.20261209-2"]
  cache-to = concat(
    CACHE_WRITE == "star-catalog-standard" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-standard:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "star-catalog-standard" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-standard:buildcache-gaia_dr4.20261209-2,mode=max,ignore-error=true"] : [],
  )
}

target "star-catalog-full" {
  description = "A Gaia DR4 star catalog of 6.2 GB for celestial-solver, with more faint stars than the standard one. Data only. Not for commercial use. Credit: ESA, Gaia DPAC. Credit: ESA."
  context    = "celestial/star-catalog"
  dockerfile = "Dockerfile"
  target     = "full"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "manifest" = "toolchains/manifest"
  }
  args = {
    VERSION = "gaia_dr4.20261209"
  }
  tags       = ["ghcr.io/liken-sh/star-catalog-full:gaia_dr4.20261209-2"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/star-catalog-full:buildcache", "type=registry,ref=ghcr.io/liken-sh/star-catalog-full:buildcache-gaia_dr4.20261209-2"]
  cache-to = concat(
    CACHE_WRITE == "star-catalog-full" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-full:buildcache,mode=max,ignore-error=true"] : [],
    BRANCH_CACHE == "star-catalog-full" && CACHE_WRITE == "" ? ["type=registry,ref=ghcr.io/liken-sh/star-catalog-full:buildcache-gaia_dr4.20261209-2,mode=max,ignore-error=true"] : [],
  )
}

target "theater-operator" {
  description = "theater-operator, which routes a player to a receiver and television."
  context    = "theater-operator"
  dockerfile = "Dockerfile"
  platforms  = ["linux/amd64"]
  contexts = {
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "notices" = "notices"
  }
  args = {
    VERSION = VERSION
  }
  tags       = ["ghcr.io/liken-sh/theater-operator:${VERSION}"]
  cache-from = ["type=registry,ref=ghcr.io/liken-sh/theater-operator:buildcache"]
  cache-to   = CACHE_WRITE == "theater-operator" ? ["type=registry,ref=ghcr.io/liken-sh/theater-operator:buildcache,mode=max,ignore-error=true"] : []
}

# CI runs this target before the image's build, to copy the
# image's cache mount from .image-cache/. It is in no group.
target "bluetoothd-cache-seed" {
  context    = "bluetooth-operator"
  dockerfile = "bluetoothd/Dockerfile"
  target     = "cache-seed"
  platforms  = ["linux/amd64"]
  contexts = {
    "buildroot" = "docker-image://registry.gitlab.com/buildroot.org/buildroot/base:20250218.2110@sha256:340aa0de68e8e13e4eca70a00aaf94ec68d3a3891c28f3e7495d844829a8c958"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "manifest" = "toolchains/manifest"
    "notices" = "notices"
    "userland" = "liken/userland"
    "cache" = ".image-cache/bluetoothd"
  }
  output = ["type=cacheonly"]
}

# CI runs this target after the image's build, to copy the
# image's cache mount into .image-cache/. It is in no group.
target "bluetoothd-cache-export" {
  context    = "bluetooth-operator"
  dockerfile = "bluetoothd/Dockerfile"
  target     = "cache-export"
  platforms  = ["linux/amd64"]
  contexts = {
    "buildroot" = "docker-image://registry.gitlab.com/buildroot.org/buildroot/base:20250218.2110@sha256:340aa0de68e8e13e4eca70a00aaf94ec68d3a3891c28f3e7495d844829a8c958"
    "debian" = "docker-image://debian:sid-slim@sha256:519babd7eb8bea95d110bfcd2c322c1a4ddb453dcba0aec454073917eec5d28a"
    "golang" = "docker-image://golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50"
    "kubernetes" = "kubernetes"
    "manifest" = "toolchains/manifest"
    "notices" = "notices"
    "userland" = "liken/userland"
  }
  output = ["type=local,dest=.image-cache/bluetoothd"]
}
