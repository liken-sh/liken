# The operator's image: one static Go binary, the CA bundle every TLS call
# reads, and nothing else. The operator holds the cluster credentials and
# writes every status, so its image carries no shell, no libc, and no other
# tools.
# The two facts that open a media file, the probe with ffprobe and trickplay
# with ffmpeg, run on the image Dockerfile.ffmpeg builds instead, because a
# static ffmpeg loads no VA-API driver. The media browser and the Corrosion
# sidecar build from media-browser/Dockerfile and corrosion/Dockerfile, and the
# release ships the four together.

FROM golang AS build
# proxy.golang.org sometimes drops a module download partway through
# the stream. With the default comma, `go` tries the origin only when
# the proxy answers 404 or 410, so a dropped stream fails the build.
# With a pipe, `go` fetches the module from its origin after any proxy
# error, with the git that this image includes. `GOSUMDB` keeps its
# default, so the checksum database still verifies a module that `go`
# fetched from its origin.
ENV GOPROXY="https://proxy.golang.org|direct"
WORKDIR /src
# The module files come first, so a source edit reuses the cached
# download layer.
COPY go.mod go.sum ./
# go.mod replaces the shared kubernetes module with ../kubernetes, and
# the build takes that directory as a second build context named
# kubernetes. It lands at /kubernetes, the same place relative to /src
# that kubernetes/ has relative to this component. Its module file
# comes first for the same reason as this module's. go.mod replaces
# mqtt-operator's module the same way, for the Go types of the Broker in
# its mqtt package, from the build context named mqtt, and
# sqlite-operator's, for the client of its agent in its notify package,
# from the build context named sqlite.
COPY --from=kubernetes go.mod go.sum /kubernetes/
COPY --from=mqtt go.mod /mqtt-operator/
COPY --from=sqlite go.mod /sqlite-operator/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY --from=mqtt mqtt/ /mqtt-operator/mqtt/
COPY --from=sqlite notify/ /sqlite-operator/notify/
COPY *.go ./
COPY subtitletracks/ ./subtitletracks/
# CGO_ENABLED=0 with -trimpath is liken's own build discipline: a
# static binary with no paths from the build machine in it. It runs
# from scratch, where there is no loader to need.
#
# The image carries two builds of the program. /library-operator is the
# full build, and the operator runs it. /library-operator-pod is the pod
# build, with the build tag pod, and every pod and Job the operator
# creates runs it. The pod build leaves out client-go, which the
# operator's watches and its Lease link, so the program that each
# catalog pod and each library Job runs is much smaller than the full
# build. operate_pod.go says why.
#
# -ldflags sets main.version, which the program gives to a metadata
# provider that asks its clients for their version.
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /library-operator . \
    && CGO_ENABLED=0 go build -trimpath -tags pod -ldflags "-s -w -X main.version=${VERSION}" -o /library-operator-pod .
# The license files of the Go standard library and of each module that
# the two binaries link. notices/go.sh says why the image needs them.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices . \
    && CGO_ENABLED=0 GOFLAGS=-tags=pod sh /go.sh /notices .

FROM scratch
COPY --from=build /library-operator /library-operator
COPY --from=build /library-operator-pod /library-operator-pod
COPY --from=build /notices /
# A scratch image carries no trust store, and every TLS call fails without
# one. The bundle is the one that the trust component pins for every
# image of liken, with its notice.
COPY --from=trust / /
ENTRYPOINT ["/library-operator"]
