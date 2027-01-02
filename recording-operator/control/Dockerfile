# Builds studio-control, one static program on nothing else, with the programs
# of a studio that talk to the Kubernetes API. It has no CA bundle, because
# the kubelet mounts the certificate authority of the API server into the pod.
FROM rust AS build

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

# crt-static links glibc into the program, from the static library that the
# rust image has, so the final image needs no loader and no library.
#
# CARGO_BUILD_TARGET names the machine that builds. With a target named,
# cargo leaves the flag out of the build scripts and the procedural macros,
# which it loads as shared libraries.
ENV RUSTFLAGS="-C target-feature=+crt-static"

# The manifests and empty sources come first, so a source edit reuses the
# layer with the compiled dependencies. --locked fails the build when
# Cargo.lock needs a change. rust-toolchain.toml stays out, because rustup
# would download the components that only the tests need. The crates chord,
# evdev, recording, and screen-contract are path dependencies outside this
# directory, and have the same paths relative to /studio/control here.
WORKDIR /studio/control
COPY Cargo.toml Cargo.lock ./
COPY --from=chord Cargo.toml /midi-operator/chord/
COPY --from=evdev Cargo.toml /evdev/
COPY --from=recording Cargo.toml /studio/recording/
COPY --from=screen-contract Cargo.toml /studio/screen-contract/
RUN mkdir -p src /midi-operator/chord/src /evdev/src /studio/recording/src /studio/screen-contract/src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs \
    && : > /midi-operator/chord/src/lib.rs \
    && : > /evdev/src/lib.rs \
    && : > /studio/recording/src/lib.rs \
    && : > /studio/screen-contract/src/lib.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked

COPY src/ src/
COPY --from=chord src/ /midi-operator/chord/src/
COPY --from=evdev src/ /evdev/src/
COPY --from=recording src/ /studio/recording/src/
COPY --from=screen-contract src/ /studio/screen-contract/src/
COPY static-libc.sh /
COPY --from=notices cargo.sh /
# touch makes the sources newer than the empty ones, so cargo compiles them
# again. cargo.sh copies the license files of the standard library and of
# each linked crate. It runs in the same RUN as the build because a cache
# mount exists only during the RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs /midi-operator/chord/src/lib.rs /evdev/src/lib.rs \
        /studio/recording/src/lib.rs /studio/screen-contract/src/lib.rs \
    && export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked \
    && cp "target/$CARGO_BUILD_TARGET/release/studio-control" /studio-control \
    && sh /cargo.sh /notices \
    && sh /static-libc.sh /notices

FROM scratch
COPY --from=build /studio-control /studio-control
COPY --from=build /notices /
# The conductor of the same pod runs as this user too (conductorpod.go).
USER 65534:65534
# Fails the build when the program needs a file that the image doesn't have.
RUN ["/studio-control", "--help"]
ENTRYPOINT ["/studio-control"]
