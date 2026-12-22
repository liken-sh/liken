# The star catalog images: one catalog file of celestial-solver in each,
# with its license and its SBOM record, and no program. Each size is a
# stage, and each image builds one of them.
#
# The catalog is /catalog.bin in every size, so a pod changes from one
# size to another by its image reference alone. Its mode lets any user
# read it, because the solver does not run as root.
#
# The catalog is the first layer, on scratch, and nothing from this
# repository is in it. So a new revision that changes a notice, or the
# Go image that builds the record, writes the same bytes for this layer,
# and a node that has the old revision does not download the catalog
# again.
#
# BuildKit fetches each file with ADD, by its checksum. It finds the
# layer in the build cache on ghcr.io by the checksum too, so it asks
# Dropbox for a file only when the file changes.

# syft finds no package in a file that a build fetches, so each image
# has a CycloneDX record of its catalog, which image-sbom writes from
# pin.toml. image-sbom records every entry of the file that it reads,
# so awk gives it a file with the entry of one catalog. The build
# context manifest is toolchains/manifest.
FROM golang AS record
WORKDIR /src
COPY --from=manifest . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /image-sbom ./image-sbom
COPY pin.toml /pin.toml
RUN mkdir /pins /records \
    && for size in small standard full; do \
        awk -v entry="[catalog-$size]" '/^\[/ { inside = ($0 == entry) } inside' /pin.toml > "/pins/$size.toml" \
        && /image-sbom -out "/records/star-catalog-$size.cdx.json" "/pins/$size.toml" \
        || exit 1; \
    done

FROM scratch AS small
ADD --chmod=444 --checksum=sha256:0851efc7b36a89c37f9b4481d21e6dba3e0a87a80d2490f8f38386e7b6ea5919 \
    https://dl.dropboxusercontent.com/scl/fo/qfixpij6puo3wxo9k1lvq/AKuvxY7PZmgKT8C6J14tV8s/Gaia-DR4/catalog-small.bin?rlkey=j86pm4vsjs1ys5p3iwj3du0s7 /catalog.bin
COPY --chmod=444 data/LICENSE data/NOTICE /
COPY --from=record --chmod=u=rwX,go=rX /records/star-catalog-small.cdx.json /usr/share/doc/liken/star-catalog-small.cdx.json

FROM scratch AS standard
ADD --chmod=444 --checksum=sha256:1bfa0493749d546fbed64d6f191c237c072f8188644928cc66e165743d913210 \
    https://dl.dropboxusercontent.com/scl/fo/qfixpij6puo3wxo9k1lvq/AMwUE-zrummWucHOM4T18Lg/Gaia-DR4/catalog-standard.bin?rlkey=j86pm4vsjs1ys5p3iwj3du0s7 /catalog.bin
COPY --chmod=444 data/LICENSE data/NOTICE /
COPY --from=record --chmod=u=rwX,go=rX /records/star-catalog-standard.cdx.json /usr/share/doc/liken/star-catalog-standard.cdx.json

FROM scratch AS full
ADD --chmod=444 --checksum=sha256:b79fb865f8c8ea074c5ca68668222d26b31528bc0b2ff39d370044a856c6140f \
    https://dl.dropboxusercontent.com/scl/fo/qfixpij6puo3wxo9k1lvq/ALFDU04J8Xdw43_GsKhFePo/Gaia-DR4/catalog-full.bin?rlkey=j86pm4vsjs1ys5p3iwj3du0s7 /catalog.bin
COPY --chmod=444 data/LICENSE data/NOTICE /
COPY --from=record --chmod=u=rwX,go=rX /records/star-catalog-full.cdx.json /usr/share/doc/liken/star-catalog-full.cdx.json
