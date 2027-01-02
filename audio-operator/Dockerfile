# The image for every container of the audio-operator pod and of the
# audio-api Deployment. PipeWire and WirePlumber ship in this image, not
# in the read-only OS image that liken machines boot. It has four programs
# of this component: /audio-operator in Go, and in Rust /audio-daemons, the
# first process of the containers of the two daemons, /audio-capture, which
# the audio-capture pods run, and /allow-realtime, which the operator copies
# to the machine.

FROM rust AS cargo
# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin
COPY --from=notices cargo.sh /

# The program links the glibc and the libgcc of the closure below. The crate
# supervise is a path dependency outside this directory, and has the same
# path relative to the crate here.
FROM cargo AS build-daemons
WORKDIR /liken/audio-operator/daemons
COPY --from=kubernetes supervise/Cargo.toml /liken/kubernetes/supervise/
COPY --from=kubernetes supervise/src /liken/kubernetes/supervise/src
COPY daemons/Cargo.toml daemons/Cargo.lock ./
COPY daemons/src src
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked \
    && cp target/release/audio-daemons /audio-daemons \
    && sh /cargo.sh /notices

# The capture server is a client of PipeWire. pipewire-sys makes its bindings
# from the installed headers, so the headers come from the same snapshot as
# the library in the closure below, and only the toolchain comes from the
# `rust` image, whose Debian has an older PipeWire. bindgen loads libclang.
FROM debian AS build-capture
ARG SNAPSHOT
COPY --from=builder snapshot.sh snapshot.sha256 /
RUN sh /snapshot.sh "$SNAPSHOT" \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        gcc \
        libc6-dev \
        libclang-dev \
        libpipewire-0.3-dev \
        pkg-config \
    && rm -rf /var/lib/apt/lists/*
COPY --from=cargo /usr/local/rustup /usr/local/rustup
COPY --from=cargo /usr/local/cargo /usr/local/cargo
ENV RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    PATH=/usr/local/cargo/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
COPY --from=notices cargo.sh /
# The crates metricsport and podtls are path dependencies outside this
# directory, and have the same paths relative to the crate here.
WORKDIR /liken/audio-operator/capture
COPY --from=kubernetes metricsport/Cargo.toml /liken/kubernetes/metricsport/
COPY --from=kubernetes metricsport/src /liken/kubernetes/metricsport/src
COPY --from=kubernetes podtls/Cargo.toml /liken/kubernetes/podtls/
COPY --from=kubernetes podtls/src /liken/kubernetes/podtls/src
COPY capture/Cargo.toml capture/Cargo.lock ./
COPY capture/src src
# The version goes into the liken_build_info metric.
ARG VERSION=dev
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    VERSION="${VERSION}" cargo auditable build --release --locked \
    && cp target/release/audio-capture /audio-capture \
    && sh /cargo.sh /notices

# The hook runs on the machine, which has no C library, so crt-static links
# glibc into it. CARGO_BUILD_TARGET names the machine that builds. With a
# target named, cargo leaves the flag out of the build scripts, which it
# runs itself. The program is static only when no library is in its list of
# needed ones, and the last command fails the build otherwise.
FROM cargo AS build-realtime
ENV RUSTFLAGS="-C target-feature=+crt-static"
WORKDIR /liken/audio-operator/realtime
COPY realtime/Cargo.toml realtime/Cargo.lock realtime/static-libc.sh ./
COPY realtime/src src
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked \
    && cp "target/$CARGO_BUILD_TARGET/release/allow-realtime" /allow-realtime \
    && sh /cargo.sh /notices \
    && sh static-libc.sh /notices \
    && ! readelf -d /allow-realtime | grep NEEDED

FROM golang AS build
# proxy.golang.org sometimes drops a module download partway through.
# With the default comma separator, go falls back to the origin only
# when the proxy returns 404 or 410, so a dropped download fails the
# build. With a pipe, go falls back to the origin after any proxy
# error, using the git in this image. GOSUMDB keeps its default, so
# the checksum database still verifies modules fetched from the origin.
ENV GOPROXY="https://proxy.golang.org|direct"
WORKDIR /src
COPY go.mod go.sum ./
# go.mod replaces the kubernetes module with ../kubernetes. The build
# copies the build context named kubernetes to /kubernetes, so
# ../kubernetes resolves from /src as it does from this component.
COPY --from=kubernetes go.mod go.sum /kubernetes/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY *.go ./
# -ldflags sets main.version, which the liken_build_info metric
# reports, so a running pod shows which release it was built from.
ARG VERSION=dev
# The binary is static, so it does not use the loader and libc that
# the closure ships.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /audio-operator .
# The license files of the Go standard library and of each module the
# binary links. See notices/go.sh.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

# The packages come from the same Debian image and snapshot date as
# the base images. audio-closure.sh names module paths under
# pipewire-0.3, spa-0.2, and wireplumber-0.5, so a snapshot that moves
# one of those versions fails this build, which means the module list
# needs review. snapshot.sh and closure.sh come from vulkan/, passed
# as the build context named builder. SNAPSHOT is vulkan's version.
FROM debian AS closure
ARG SNAPSHOT
COPY --from=builder snapshot.sh snapshot.sha256 closure.sh /
# pipewire-bin provides pw-dump, which the operator runs to read the
# graph, and the other pw-* tools. wireplumber links each client's
# stream to the sink the client names, and provides wpctl.
#
# libspa-0.2-bluetooth provides the bluez5 SPA plugin and the A2DP
# codec plugins. The plugin registers the media endpoint with
# bluetoothd, receives the transport file descriptor, and encodes the
# audio, so Bluetooth playback needs nothing else from the host.
#
# flac and opus-tools provide the two encoders that the capture
# server runs. libopus is already installed for the bluez5 codec
# plugin, so opus-tools only adds the opusenc encoder.
RUN sh /snapshot.sh "$SNAPSHOT" \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        pipewire \
        pipewire-bin \
        wireplumber \
        libspa-0.2-bluetooth \
        flac \
        opus-tools \
    && rm -rf /var/lib/apt/lists/*
# closure.sh also writes the copyright file of each Debian package
# that supplied files to the closure, the list of those packages and
# their sources, and the dpkg record of each package, which syft and
# Trivy read.
COPY audio-closure.sh /
RUN sh /audio-closure.sh /out

FROM scratch
# The record of the glibc in the static hook comes first, because it has an
# os-release too, and the one of the closure has to stay.
COPY --from=build-realtime /notices /
COPY --from=closure /out /

# The operator depends on this configuration, so it is part of the
# image and a deployment cannot change it. Each file gives its reasons.
# The files go under /usr/share because the pod mounts an emptyDir over
# /etc/pipewire/pipewire.conf.d and /etc/wireplumber/wireplumber.conf.d,
# which would hide anything placed there. WirePlumber reads /usr/share
# before /etc, so the declare container's fragment overrides these.
#
# The PipeWire node declarations and the fragment that enables
# WirePlumber's Bluetooth monitor are not in the image. The declare
# container writes them into those emptyDirs at pod start, from the
# cards and the media bus that the claim allocated.
COPY config/50-audio-operator.conf /usr/share/wireplumber/wireplumber.conf.d/
COPY config/51-access-rules.conf /usr/share/wireplumber/wireplumber.conf.d/
# The linking hook that 50-audio-operator.conf requires. WirePlumber
# finds a script by its path under /usr/share/wireplumber/scripts.
COPY config/restore-device-ports.lua /usr/share/wireplumber/scripts/liken/
COPY config/50-pipewire-access.conf /usr/share/pipewire/pipewire.conf.d/
COPY config/50-pipewire-log.conf /usr/share/pipewire/pipewire.conf.d/

COPY --from=build-daemons /audio-daemons /audio-daemons
COPY --from=build-daemons /notices /
COPY --from=build-capture /audio-capture /audio-capture
COPY --from=build-capture /notices /
COPY --from=build-realtime /allow-realtime /allow-realtime
COPY --from=build /audio-operator /audio-operator
COPY --from=build /notices /

# The pod's other containers set their own command or args. The image
# has no shell, so every command in a pod spec is a binary path.
ENTRYPOINT ["/audio-operator"]
