# The image holds one static Go binary and its license notices, with no
# shell, no libc, and no tools. It has no CA bundle, because the
# operator's only TLS connection is to the API server, whose certificate
# authority the kubelet mounts into the pod.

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
COPY behringer ./behringer
COPY mixer ./mixer
COPY studio ./studio
# CGO_ENABLED=0 builds a static binary, which runs on scratch without a
# dynamic loader. The version goes into the binary for the metric
# liken_build_info.
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /studio-operator .
# notices/go.sh copies the license files of the Go standard library
# and of each module that the binary links.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

FROM scratch
COPY --from=build /studio-operator /studio-operator
COPY --from=build /notices /
USER 65534:65534
ENTRYPOINT ["/studio-operator"]
