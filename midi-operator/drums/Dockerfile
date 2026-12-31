# The image holds one static Go binary, its license notices, the MIDI files
# that it plays, and their list for the operator.
#
# The build context is midi-operator/, because the drums are a package of that
# module. They import only the standard library and the packages chord, clock,
# grid, and midifile, so the build downloads no module.

FROM golang AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY chord ./chord
COPY clock ./clock
COPY grid ./grid
COPY midifile ./midifile
COPY drums ./drums
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /drums ./drums
# The first command makes the MIDI files from the text in drums/patterns. The
# second one checks that the drums can play them, and writes /sequencer.yaml.
RUN CGO_ENABLED=0 go run ./drums/patterns drums/patterns /patterns \
    && /drums index
# notices/go.sh copies the license files of the Go standard library.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices ./drums

FROM scratch
COPY --from=build /drums /drums
COPY --from=build /notices /
COPY --from=build /patterns /patterns
# The image's user owns the list, so that `RUN ["/drums", "index"]` can write
# it again in an image that starts from this one.
COPY --from=build --chown=65534:65534 /sequencer.yaml /sequencer.yaml
USER 65534:65534
ENTRYPOINT ["/drums"]
