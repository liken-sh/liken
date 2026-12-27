# The image of htdemucs_6s: the weights of the model in ONNX form, their
# description, where they came from, their license, and their SBOM
# record, and no program. The files are at the root of the image, so a
# pod mounts the image as a volume and names that directory as the
# model. Every user can read them.
#
# The model in the image is not the published file. The build folds the
# published file's constants with ONNX Runtime, because some runtimes
# take minutes to load the published one. data/NOTICE has both digests.
#
# The folded model is the first layer, on scratch. Its time of change is
# set to 1970, and nothing else from this repository is in the layer. So
# a new revision that changes a notice, or the Go image that builds the
# record, writes the same bytes for this layer, and a node that has the
# old revision does not download the model again.
#
# BuildKit fetches each file with ADD, by its checksum. It finds the
# layers in the build cache on ghcr.io by the checksums too.

# ONNX Runtime and the packages it imports, and the published file.
# None of this stage is in the image but the folded model.
FROM python AS fold
ADD --checksum=sha256:48b878f9551d465aa79ee94ecaf49a1f6b5d27f2975efa775ded374db14d0af1 \
    https://files.pythonhosted.org/packages/94/b5/cd55e7f1dfcf2e5fbf3a6915a8c6b4cf81df091e81de2db40e58357ffba4/onnxruntime-1.32.0-cp314-cp314-manylinux_2_28_x86_64.whl /wheels/
ADD --checksum=sha256:c48960d420e90cf305cb1fde0d4e6082cc90512cda87a9acf0b6e04e91cf4abe \
    https://files.pythonhosted.org/packages/a4/1f/fcdce1061fba2bfb2e9bfda01fbd8132d5f7522a4f7c8e2b2f629d54ee38/numpy-2.5.5-cp314-cp314-manylinux_2_27_x86_64.manylinux_2_28_x86_64.whl /wheels/
ADD --checksum=sha256:4bd055200f6efc2ce1a7bdfc73c9849092b2c12b3a3f6be4d39cc1d1c4a7331d \
    https://files.pythonhosted.org/packages/f3/bc/b6e53029e29a62f5c1d0390027f4e05232454fa94a4dc888e99aaa7d78ae/protobuf-7.37.1-py3-none-any.whl /wheels/
ADD --checksum=sha256:d66fbef33012bcb895eed8254f91ced8c3d5ef4ed6019ae3fe96195edd53e6b3 \
    https://files.pythonhosted.org/packages/e6/7f/bcc7654037a71c703a330be75a85a76b0b548c8d0edbfe092a662d268724/flatbuffers-26.12.11-py3-none-any.whl /wheels/
ADD --checksum=sha256:81383611a09c1bc0b08b76e0fd5829d7c6824c65b27a6aee339da133f4233ea2 \
    https://files.pythonhosted.org/packages/ba/7b/5504f91c9c2733f693d7759e50ede5d27119d4da7e5836c46d3b5ff81d56/packaging-26.4-py3-none-any.whl /wheels/
ADD --checksum=sha256:48f8e84945579f8ab340e083339e9221e03785dbe733a52c388200b6d3ca779a \
    https://huggingface.co/StemSplitio/htdemucs-6s-onnx/resolve/49df9b6989cf2150840ea65b0bef77a2e471b678/htdemucs_6s.onnx /published/htdemucs_6s.onnx
COPY fold.py /fold.py
RUN pip install --quiet --no-index --no-deps --root-user-action=ignore /wheels/*.whl \
    && python -I /fold.py /published/htdemucs_6s.onnx /htdemucs_6s.onnx \
    && touch -d @0 /htdemucs_6s.onnx

# latest.sh --bump builds this stage alone, to read the digest of a new
# result.
FROM scratch AS folded
COPY --from=fold /htdemucs_6s.onnx /htdemucs_6s.onnx

# A result with other bytes stops the build.
FROM fold AS checked
RUN echo "13c0ab3cc058bd76047992be2cbed34c316ae6ee02d079599b7083a62d8b3424  /htdemucs_6s.onnx" | sha256sum --check

# syft finds no package in a file that a build fetches, so the image has
# a CycloneDX record of the weights, which image-sbom writes from
# pin.toml. The build context manifest is toolchains/manifest.
FROM golang AS record
WORKDIR /src
COPY --from=manifest . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /image-sbom ./image-sbom
COPY pin.toml /pin.toml
RUN /image-sbom -out /htdemucs-6s.cdx.json /pin.toml

FROM scratch
COPY --from=checked --chmod=444 /htdemucs_6s.onnx /htdemucs_6s.onnx
COPY --chmod=444 data/LICENSE data/NOTICE data/model.json /
COPY --from=record --chmod=u=rwX,go=rX /htdemucs-6s.cdx.json /usr/share/doc/liken/htdemucs-6s.cdx.json
