# Builds the splitter, which takes parts out of a song while it plays.
#
# The build and the runtime files come from one Debian snapshot, the one
# that audio-operator's PipeWire comes from. ../recorder/Dockerfile says
# why, and why this stage takes only the toolchain from the `rust` image.
#
# snapshot.sh and closure.sh come from vulkan/, passed as the build
# context named builder. SNAPSHOT is vulkan's version.
FROM debian AS deps
ARG SNAPSHOT
COPY --from=builder snapshot.sh snapshot.sha256 /
# pipewire-sys runs bindgen, which loads libclang. fetch.sh needs curl
# and xz.
RUN sh /snapshot.sh "$SNAPSHOT" \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        gcc \
        libc6-dev \
        libclang-dev \
        libpipewire-0.3-dev \
        pkg-config \
        xz-utils \
    && rm -rf /var/lib/apt/lists/*
COPY --from=rust /usr/local/rustup /usr/local/rustup
COPY --from=rust /usr/local/cargo /usr/local/cargo
ENV RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    PATH=/usr/local/cargo/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

WORKDIR /src
# The manifests and empty sources come first, so a source edit reuses
# the layer with the compiled dependencies. --locked fails the build
# when Cargo.lock needs a change. The image takes its toolchain from the
# `rust` image, so rust-toolchain.toml stays out: rustup would download
# the components that only the tests need.
COPY Cargo.toml Cargo.lock ./
# The crate playback is a path dependency outside this directory, and has the
# same path relative to /src here.
COPY --from=playback Cargo.toml Cargo.lock /playback/
RUN mkdir -p src /playback/src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs \
    && : > /playback/src/lib.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked

FROM deps AS build
COPY src/ src/
COPY --from=playback src/ /playback/src/
COPY --from=notices cargo.sh /
# touch makes the sources newer than the stub build, so cargo compiles
# them again. cargo.sh copies the license files of the standard library
# and of each linked crate. It runs in the same RUN as the build because
# a cache mount exists only during the RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs /playback/src/lib.rs \
    && cargo auditable build --release --locked \
    && cp target/release/splitter /splitter \
    && sh /cargo.sh /notices

# The files that the splitter needs at runtime. splitter-closure.sh lists
# them.
FROM debian AS closure
ARG SNAPSHOT
COPY --from=builder snapshot.sh snapshot.sha256 closure.sh /
# pipewire-bin has client.conf, which libpipewire reads before it
# connects. libstdc++6 is for OpenVINO.
RUN sh /snapshot.sh "$SNAPSHOT" \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        libgcc-s1 \
        libpipewire-0.3-0t64 \
        libpipewire-0.3-modules \
        libspa-0.2-modules \
        libstdc++6 \
        pipewire-bin \
    && rm -rf /var/lib/apt/lists/*
# OpenVINO's runtime archive, from Intel, for the newest Ubuntu release
# that Intel builds it for. latest.sh reports this pin and moves it.
ADD --checksum=sha256:017f02ec14ca05fd9bbe450d136984ea36c921b328e0e60ca2018847713089f5 \
    https://storage.openvinotoolkit.org/repositories/openvino/packages/2026.5.1/linux/openvino_toolkit_ubuntu26_2026.5.1.23908.ab249a03430_x86_64.tgz \
    /openvino.tgz
COPY splitter-closure.sh /
RUN sh /splitter-closure.sh /out /openvino.tgz

# syft finds no package in OpenVINO's archive, so the image has a
# CycloneDX record that image-sbom writes from pin.toml, and syft copies
# it into the image's SBOM. The build context manifest is
# toolchains/manifest.
FROM golang AS record
WORKDIR /src
COPY --from=manifest . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /image-sbom ./image-sbom
COPY pin.toml /pins/openvino.toml
RUN /image-sbom -out /recording-operator-splitter.cdx.json /pins/openvino.toml

FROM scratch
COPY --from=closure /out /
COPY --from=record /recording-operator-splitter.cdx.json /usr/share/doc/liken/recording-operator-splitter.cdx.json
COPY --from=build /splitter /splitter
COPY --from=build /notices /
# The loader doesn't search OpenVINO's directory, and the program looks
# for libopenvino_c.so there.
ENV LD_LIBRARY_PATH=/opt/openvino/lib
USER 1000:1000
# Fails the build when a library that the binary links is missing.
RUN ["/splitter", "--help"]
ENTRYPOINT ["/splitter"]
