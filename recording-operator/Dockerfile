# The image holds one static Go binary and its license notices, with no
# shell, no libc, and no tools. It has no CA bundle, because the
# operator's only TLS connection is to the API server, whose certificate
# authority the kubelet mounts into the pod. The time zones of the
# Recordings are in the binary (main.go).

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
# go.mod replaces three modules with directories next to this one, so the
# build takes each directory as a build context of the same name and
# copies it next to /src. Of studio-operator, the binary links
# only the packages behringer, mixer, and studio, and of midi-operator only chord.
COPY --from=kubernetes go.mod go.sum /kubernetes/
COPY --from=midi-operator go.mod go.sum /midi-operator/
COPY --from=studio-operator go.mod go.sum /studio-operator/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY --from=midi-operator chord /midi-operator/chord
COPY --from=studio-operator behringer /studio-operator/behringer
COPY --from=studio-operator mixer /studio-operator/mixer
COPY --from=studio-operator studio /studio-operator/studio
COPY *.go ./
COPY chordear ./chordear
COPY chordnet ./chordnet
COPY recording ./recording
# CGO_ENABLED=0 builds a static binary, which runs on scratch without a
# dynamic loader.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /recording-operator .
# notices/go.sh copies the license files of the Go standard library
# and of each module that the binary links.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

FROM scratch
COPY --from=build /recording-operator /recording-operator
COPY --from=build /notices /
USER 65534:65534
ENTRYPOINT ["/recording-operator"]
