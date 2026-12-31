# The image holds two static programs and their license notices, with no shell, no
# libc, and no tools. /midi-operator is the operator, in Go. /send-clock sends the
# clock of a MidiClock with spec.internal, in Rust. It's in this image because the
# operator runs its own image in that pod, so both always have the same version.
#
# The image has no CA bundle, because the operator's only TLS connection is to the
# API server, whose certificate authority the kubelet mounts into the pod.

FROM rust AS build-send-clock
WORKDIR /src
# Dockerfile.sequencers says why the build uses cargo-auditable and crt-static.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin
ENV RUSTFLAGS="-C target-feature=+crt-static"
# cargo reads the manifest of every member of the workspace, and wants a source for
# each. Only the crate clock is built, so the others get an empty one.
COPY Cargo.toml Cargo.lock static-libc.sh ./
COPY bass/Cargo.toml bass/
COPY chord/Cargo.toml chord/
COPY click/Cargo.toml click/
COPY drums/Cargo.toml drums/
COPY file-player/Cargo.toml file-player/
COPY grid/Cargo.toml grid/
COPY midifile/Cargo.toml midifile/
RUN for crate in bass chord click drums file-player grid midifile; do \
        mkdir $crate/src && : > $crate/src/lib.rs || exit 1; \
    done
COPY clock/Cargo.toml clock/
COPY clock/src clock/src
COPY --from=notices cargo.sh /
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked -p clock --bin send-clock \
    && cp "target/$CARGO_BUILD_TARGET/release/send-clock" /send-clock \
    && sh /cargo.sh /notices -p clock \
    && sh static-libc.sh /notices send-clock midi-operator

FROM golang AS build
# proxy.golang.org sometimes drops a module download partway through.
# With the default comma separator, `go` falls back to the origin only
# after a 404 or a 410, so a dropped download fails the build. With a
# pipe, `go` falls back after any proxy error. `GOSUMDB` keeps its
# default, so the checksum database still verifies those modules.
ENV GOPROXY="https://proxy.golang.org|direct"
WORKDIR /src
# The module files are copied first, so a source edit reuses the
# cached download layer.
COPY go.mod go.sum ./
# go.mod replaces the kubernetes module with ../kubernetes, so the
# build takes that directory as the build context kubernetes and copies
# it to /kubernetes, next to /src.
COPY --from=kubernetes go.mod go.sum /kubernetes/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY *.go ./
COPY changes ./changes
COPY roland ./roland
COPY sequencer ./sequencer
# CGO_ENABLED=0 builds a static binary, which runs on scratch without a
# dynamic loader.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /midi-operator .
# notices/go.sh copies the license files of the Go standard library
# and of each module that the binary links.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

FROM scratch
COPY --from=build /midi-operator /midi-operator
COPY --from=build /notices /
COPY --from=build-send-clock /send-clock /send-clock
COPY --from=build-send-clock /notices /
ENTRYPOINT ["/midi-operator"]
