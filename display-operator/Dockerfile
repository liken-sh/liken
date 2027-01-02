# This file builds three images from one Go binary.
#
#   --target display-operator
#       ghcr.io/liken-sh/display-operator: the weston image plus the
#       binary, and /display-compositor in Rust, which runs weston. The
#       DaemonSet runs both.
#   --target display-capture
#       ghcr.io/liken-sh/display-capture: the ffmpeg image plus the
#       binary. The display-capture DaemonSet runs it.
#   --target display-api
#       ghcr.io/liken-sh/display-api: the binary on `scratch`.
#
# weston and ffmpeg are base images of this repository, and the bake
# file passes the build of this commit's recipe of each as a named
# context. The operator image builds on the weston image, so a node that
# runs the compositor and Wayland clients built on the same base stores
# glibc, libdrm, and LLVM once.

FROM golang AS build
# proxy.golang.org can drop a module download partway through. With
# the default comma, `go` falls back to the origin only when the proxy
# returns 404 or 410, so the build fails. With a pipe, `go` falls back
# after any proxy error. `GOSUMDB` keeps its default, so the checksum
# database still verifies a module fetched from its origin.
ENV GOPROXY="https://proxy.golang.org|direct"
WORKDIR /src
COPY go.mod go.sum ./
# go.mod replaces the kubernetes module with ../kubernetes, so the
# build context kubernetes is copied to /kubernetes, the same path
# relative to /src. The module files are copied before the source so
# that a source edit reuses the cached download layer.
COPY --from=kubernetes go.mod go.sum /kubernetes/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY *.go ./
# The version goes into the liken_build_info metric.
ARG VERSION=dev
# The display-api image has no libc and no dynamic loader, so the
# binary must be static.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /display-operator .
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

# The program links the glibc and the libgcc of the weston image. The crate
# supervise is a path dependency outside this directory, and has the same
# path relative to the crate here.
FROM rust AS build-compositor
# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin
COPY --from=notices cargo.sh /
WORKDIR /liken/display-operator/compositor
COPY --from=kubernetes supervise/Cargo.toml /liken/kubernetes/supervise/
COPY --from=kubernetes supervise/src /liken/kubernetes/supervise/src
COPY compositor/Cargo.toml compositor/Cargo.lock ./
COPY compositor/src src
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked \
    && cp target/release/display-compositor /display-compositor \
    && sh /cargo.sh /notices

FROM weston AS display-operator
# The manifest selects the role of each container in the pod. With the
# argument declare, /display-operator writes the configuration, and with no
# argument it is the DRA driver. /display-compositor runs weston.
COPY --from=build-compositor /display-compositor /display-compositor
COPY --from=build-compositor /notices /
COPY --from=build /display-operator /display-operator
COPY --from=build /notices /

ENTRYPOINT ["/display-operator"]

# The capture server runs ffmpeg for each request, as a Wayland client
# of the compositor on the same node, through the capture socket in a
# host directory.
FROM ffmpeg AS display-capture
COPY --from=build /display-operator /display-operator
COPY --from=build /notices /

ENTRYPOINT ["/display-operator"]

# The API only calls the Kubernetes API and the capture servers, so
# it needs no library and the image has no other software to patch.
FROM scratch AS display-api
COPY --from=build /display-operator /display-operator
COPY --from=build /notices /
# deploy/api.yaml runs the API as this user.
USER 65532:65532
ENTRYPOINT ["/display-operator"]
