# The image holds one static Go binary, its license notices, and the list of
# its patterns for the operator.
#
# The build context is midi-operator/, because the click is a package of that
# module. It imports only the standard library, so the build downloads no
# module.

FROM golang AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY click ./click
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /click ./click
# notices/go.sh copies the license files of the Go standard library.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices ./click

FROM scratch
COPY --from=build /click /click
COPY --from=build /notices /
COPY click/sequencer.yaml /sequencer.yaml
USER 65534:65534
ENTRYPOINT ["/click"]
