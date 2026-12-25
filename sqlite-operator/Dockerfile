# The image has one static Go binary and its license notices, with no
# shell, no libc, and no tools. The operator, both containers of the
# node DaemonSet, and the keeper pods run it, each with its own
# subcommand. The CSI plugin mounts with system calls, so the image
# needs no mount program.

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
COPY mounts/ mounts/
COPY notify/ notify/
COPY peers/ peers/
COPY reads/ reads/
COPY replica/ replica/
COPY sqlite/ sqlite/
COPY store/ store/
COPY watchdir/ watchdir/
# CGO_ENABLED=0 builds a static binary, which runs on scratch without a
# dynamic loader. The SQLite library is Go code too, so it needs no C
# compiler.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /sqlite-operator .
# notices/go.sh copies the license files of the Go standard library
# and of each module that the binary links.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

# The agent and the plugin run as root, because they own the files of
# the copies and mount them, so the image sets no user. The manifests
# set the user of the operator and of the keepers.
FROM scratch
COPY --from=build /sqlite-operator /sqlite-operator
COPY --from=build /notices /
ENTRYPOINT ["/sqlite-operator"]
