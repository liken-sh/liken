# The operator's image: one static Go binary on scratch, with no shell,
# libc, or tools. The operator holds the cluster credentials, so the
# image has nothing in it to attack beyond the binary.
#
# The component's other images build from the Dockerfiles beside this
# one, and package.toml lists them. A release ships every image of the component together.

FROM golang AS build
# With the default comma, `go` falls back to the module's origin only
# when the proxy returns 404 or 410, so a download that proxy.golang.org
# drops partway fails the build. With a pipe, `go` falls back to the
# origin after any proxy error, using the git in this image. GOSUMDB
# keeps its default, so the checksum database still verifies modules
# fetched from the origin.
ENV GOPROXY="https://proxy.golang.org|direct"
WORKDIR /src
# Module files first, so a source edit reuses the cached download layer.
COPY go.mod go.sum ./
# go.mod replaces the kubernetes module with ../kubernetes, so the
# `kubernetes` build context is copied to /kubernetes, the same path
# relative to /src. Its module files come first for the same reason.
COPY --from=kubernetes go.mod go.sum /kubernetes/
# go.mod also replaces mqtt-operator with ../mqtt-operator. The build
# context `mqtt` supplies its module files and the package of the Broker
# type, which the operator reads, at /mqtt-operator.
COPY --from=mqtt go.mod go.sum /mqtt-operator/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY --from=mqtt mqtt/*.go /mqtt-operator/mqtt/
COPY *.go ./
# The api role embeds the OpenAPI document at compile time.
COPY openapi.json ./
# scratch has no loader, so CGO_ENABLED=0 builds a static binary.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /media-operator .
# License files of the Go standard library and of each module that the
# binary links. notices/go.sh says why the image needs them.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

FROM scratch
# The trust component's CA bundle. A bus client checks an external
# Broker that names no CA against it, as Go reads it from
# /etc/ssl/certs.
COPY --from=trust / /
COPY --from=build /media-operator /media-operator
COPY --from=build /notices /
ENTRYPOINT ["/media-operator"]
