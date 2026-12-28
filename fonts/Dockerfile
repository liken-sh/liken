# The fonts image: a font for every script but the ones of Noto Sans,
# which is in brand/fonts/, color emoji, and a last resort, with their
# notice and their SBOM record. It has only files. An image that draws
# text copies all of them, in the first line after its last FROM:
#
#   FROM vulkan
#   COPY --link --from=fonts / /
#
# The position matters. A node unpacks a layer once for each different
# stack of layers under it. So images that start from the same base and
# copy the fonts first share one unpacked copy, and an image that copies
# them after a layer of its own has a second copy. --link makes the
# layer without reading the layers under it, so its digest is the same
# in every image, and a node downloads it once.

# syft finds no package in a file that a build fetches, so the image
# has a CycloneDX record of the fonts that image-sbom writes from
# pin.toml, and syft copies its components into the SBOM of this image
# and of every image that copies this one. The build context manifest
# is toolchains/manifest, the reader of the pin manifests.
FROM golang AS record
WORKDIR /src
COPY --from=manifest . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /image-sbom ./image-sbom
COPY pin.toml /pins/fonts.toml
RUN /image-sbom -out /fonts.cdx.json /pins/fonts.toml

# fetch.sh downloads every font by the URL and the digest in pin.toml.
# An ADD --checksum for each font would need a second copy of every
# digest here, and one layer for each font, which is more layers than
# Docker's storage driver accepts.
FROM golang AS fetch
COPY --from=toolchains pin.sh /toolchains/
COPY fetch.sh pin.toml /fonts/
RUN bash /fonts/fetch.sh /tree/usr/share/fonts

# The tree gets one owner, one set of modes, and one time, the date in
# VERSION. So two builds of one recipe make the same layer.
FROM fetch AS tree
ARG VERSION
COPY copyright /tree/usr/share/doc/fonts/copyright
COPY --from=record /fonts.cdx.json /tree/usr/share/doc/liken/fonts.cdx.json
RUN chmod -R u=rwX,go=rX /tree \
    && find /tree -exec touch -d "${VERSION} 00:00:00Z" {} +

FROM scratch
COPY --from=tree /tree/ /
