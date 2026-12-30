# The image holds one static Go binary, its license notices, the patterns that
# it plays, and their list for the operator.
#
# The build context is midi-operator/, because the bass is a package of that
# module. It imports only the standard library and the packages chord, clock,
# and grid, so the build downloads no module.

FROM golang AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY chord ./chord
COPY clock ./clock
COPY grid ./grid
COPY bass ./bass
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /bass ./bass
# The second command checks the patterns, and writes /sequencer.yaml.
RUN cp -r bass/patterns /patterns && /bass index
# notices/go.sh copies the license files of the Go standard library.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices ./bass

FROM scratch
COPY --from=build /bass /bass
COPY --from=build /notices /
COPY --from=build /patterns /patterns
# The image's user owns the list, so that `RUN ["/bass", "index"]` can write it
# again in an image that starts from this one.
COPY --from=build --chown=65534:65534 /sequencer.yaml /sequencer.yaml
USER 65534:65534
ENTRYPOINT ["/bass"]
