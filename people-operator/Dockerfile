# The image holds one static Go binary, its license notices, a CA
# bundle, and fonts, with no shell, no libc, and no tools. The binary decodes
# pictures from outside the cluster, in the operator, which has the
# cluster credentials, and in the baker pods. A flaw in a decoder
# therefore gives an attacker no programs to run.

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
# go.mod replaces the kubernetes and brand modules with ../kubernetes
# and ../brand, so the build takes those directories as the build
# contexts kubernetes and brand and copies them next to /src. The binary
# embeds the brand's font from the package brand/fonts, and uses no
# other package of brand.
COPY --from=kubernetes go.mod go.sum /kubernetes/
COPY --from=brand go.mod go.sum /brand/
RUN go mod download
COPY --from=kubernetes . /kubernetes/
COPY --from=brand fonts/fonts.go fonts/NotoSans-SemiBold.ttf /brand/fonts/
COPY *.go ./
# CGO_ENABLED=0 builds a static binary, which runs on scratch without a
# dynamic loader.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /people-operator .
# notices/go.sh copies the license files of the Go standard library
# and of each module that the binary links.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices .

FROM scratch
# The fonts that draw the initials of a name in a script that the
# brand's font does not have, such as Japanese or Arabic. The copy is the
# first layer, so a node keeps one copy of it for the images that do the
# same on the same base.
COPY --link --from=fonts / /
COPY --from=build /people-operator /people-operator
COPY --from=build /notices /
# The SIL Open Font License asks that it travel with the font that the
# binary embeds.
COPY --from=brand fonts/LICENSE.md /usr/share/doc/noto-sans/LICENSE.md
# scratch has no CA certificates, so without this bundle every HTTPS
# picture fetch fails. The trust component pins one bundle for every
# `liken` image.
COPY --from=trust / /
ENTRYPOINT ["/people-operator"]
