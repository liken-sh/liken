# Builds the recorder, the program that the recorder pod, the archive Job,
# the player, the conductor, the tuner, and the chord finder run.
#
# The build and the runtime files come from one Debian snapshot, the one
# that audio-operator's PipeWire comes from. The `rust` image is Debian
# trixie, whose PipeWire is older. pipewire-sys generates its bindings
# from the installed headers, so a build there could read a structure in
# shared memory with a different layout than the daemon wrote. So this
# stage takes only the toolchain from the `rust` image.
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
# The crates chord-ear, hearing, and playback are path dependencies outside this directory,
# and have the same paths relative to /src here. chord-ear takes the crate chord from
# midi-operator in the same way.
COPY --from=chord Cargo.toml Cargo.lock /midi-operator/chord/
COPY --from=chord-ear Cargo.toml Cargo.lock /chord-ear/
COPY --from=hearing Cargo.toml Cargo.lock /hearing/
COPY --from=playback Cargo.toml Cargo.lock /playback/
RUN mkdir -p src smoke /midi-operator/chord/src /chord-ear/src /hearing/src /playback/src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs \
    && : > /midi-operator/chord/src/lib.rs \
    && : > /chord-ear/src/lib.rs \
    && : > /hearing/src/lib.rs \
    && : > /playback/src/lib.rs \
    && mkdir /chord-ear/examples \
    && echo 'fn main() {}' | tee smoke/signal.rs smoke/mixer.rs > /chord-ear/examples/pack.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked

FROM deps AS build
COPY src/ src/
COPY --from=chord src/ /midi-operator/chord/src/
COPY --from=chord-ear src/ /chord-ear/src/
COPY --from=chord-ear net/own/ /chord-ear/net/own/
COPY --from=hearing src/ /hearing/src/
COPY --from=playback src/ /playback/src/
COPY --from=notices cargo.sh /
# touch makes the sources newer than the stub build, so cargo compiles
# them again. cargo.sh copies the license files of the standard library
# and of each linked crate. It runs in the same RUN as the build because
# a cache mount exists only during the RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs /midi-operator/chord/src/lib.rs /chord-ear/src/lib.rs \
        /hearing/src/lib.rs /playback/src/lib.rs \
    && cargo auditable build --release --locked \
    && cp target/release/recorder /recorder \
    && sh /cargo.sh /notices

# The files of PipeWire's client library that the recorder needs at
# runtime. recorder-closure.sh lists them.
FROM debian AS closure
ARG SNAPSHOT
COPY --from=builder snapshot.sh snapshot.sha256 closure.sh /
# pipewire-bin has client.conf, which libpipewire reads before it
# connects.
RUN sh /snapshot.sh "$SNAPSHOT" \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        libgcc-s1 \
        libpipewire-0.3-0t64 \
        libpipewire-0.3-modules \
        libspa-0.2-modules \
        pipewire-bin \
    && rm -rf /var/lib/apt/lists/*
COPY recorder-closure.sh /
RUN sh /recorder-closure.sh /out

FROM scratch AS recorder
COPY --from=closure /out /
COPY --from=build /recorder /recorder
COPY --from=build /notices /
# The recorder pod and the archive Job run as this user, and both need
# to read and delete the files that the recorder writes.
USER 1000:1000
# Fails the build when a library that the binary links is missing. It
# doesn't load PipeWire's modules, which the smoke check covers.
RUN ["/recorder", "--help"]
ENTRYPOINT ["/recorder"]

# The virtual source and the virtual mixer of the smoke checks. The stage smoke has them on the
# recorder's image, so that they use the same client library. No release publishes that stage.
FROM build AS build-smoke
COPY smoke/signal.rs smoke/mixer.rs smoke/slow_disk.c smoke/
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch smoke/signal.rs smoke/mixer.rs \
    && cargo auditable build --release --locked --example signal --example mixer \
    && cp target/release/examples/signal target/release/examples/mixer / \
    && cc -shared -fPIC -O2 -Wall -Werror -o /slow_disk.so smoke/slow_disk.c

# The smoke checks play and record files with pw-cat, which needs libsndfile
# and its codecs. The mixer mixes several streams, and libpipewire needs the
# plugin audiomixer for that. Without it, only the first stream is heard. No
# program of the recorder has more than one link to a port.
FROM closure AS closure-smoke
RUN . /closure.sh \
    && collect /out "/usr/bin/pw-cat $lib/spa-0.2/audiomixer/libspa-audiomixer.so" ""

FROM recorder AS smoke
COPY --from=closure-smoke /out /
COPY --from=build-smoke /signal /mixer /slow_disk.so /
ENTRYPOINT ["/signal"]
