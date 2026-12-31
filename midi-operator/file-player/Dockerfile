# The image holds one static Go binary, its license notices, a few tunes, and their
# list for the operator.
#
# The build context is midi-operator/, because the file player is a package of that
# module. It imports only the standard library and the packages changes, chord,
# clock, and midifile, so the build downloads no module.

FROM golang AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY changes ./changes
COPY chord ./chord
COPY clock ./clock
COPY midifile ./midifile
COPY file-player ./file-player
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /file-player ./file-player
# The first command makes the tunes. The second one checks that the program can play
# them, and writes /sequencer.yaml.
RUN CGO_ENABLED=0 go run ./file-player/tunes /files \
    && /file-player index
# notices/go.sh copies the license files of the Go standard library.
COPY --from=notices go.sh /
RUN CGO_ENABLED=0 sh /go.sh /notices ./file-player

FROM scratch
COPY --from=build /file-player /file-player
COPY --from=build /notices /
COPY --from=build /files /files
# The image's user owns the list, so that `RUN ["/file-player", "index"]` can write
# it again in an image that starts from this one.
COPY --from=build --chown=65534:65534 /sequencer.yaml /sequencer.yaml
USER 65534:65534
ENTRYPOINT ["/file-player"]
