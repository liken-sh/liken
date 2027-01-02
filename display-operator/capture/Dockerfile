# Builds the capture server on the ffmpeg image. The server starts ffmpeg for
# each capture, and takes the frames from the compositor on the same node
# through the capture socket in a host directory.
FROM rust AS build

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

# The manifests and empty sources come first, so a source edit reuses the
# layer with the compiled dependencies. --locked fails the build when
# Cargo.lock needs a change. rust-toolchain.toml stays out, because rustup
# would download the components that only the tests need. The crates
# metricsport and podtls are path dependencies outside this directory, and
# have the same paths relative to /display-operator/capture here.
WORKDIR /display-operator/capture
COPY Cargo.toml Cargo.lock ./
COPY --from=metricsport Cargo.toml /kubernetes/metricsport/
COPY --from=podtls Cargo.toml /kubernetes/podtls/
RUN mkdir -p src /kubernetes/metricsport/src /kubernetes/podtls/src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs \
    && : > /kubernetes/metricsport/src/lib.rs \
    && : > /kubernetes/podtls/src/lib.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked

COPY src/ src/
COPY --from=metricsport src/ /kubernetes/metricsport/src/
COPY --from=podtls src/ /kubernetes/podtls/src/
COPY --from=notices cargo.sh /
# The version goes into the liken_build_info metric.
ARG VERSION=dev
# touch makes the sources newer than the empty ones, so cargo compiles them
# again. cargo.sh copies the license files of the standard library and of
# each linked crate. It runs in the same RUN as the build because a cache
# mount exists only during the RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs /kubernetes/metricsport/src/lib.rs /kubernetes/podtls/src/lib.rs \
    && VERSION="${VERSION}" cargo auditable build --release --locked \
    && cp target/release/display-capture /display-capture \
    && sh /cargo.sh /notices
# The program has code that wayland-scanner made from the protocol file of
# weston, so the image has the copyright notice and the license of that file.
RUN mkdir -p /notices/usr/share/doc/weston-output-capture \
    && sed -n '/<copyright>/,/<\/copyright>/{//!p}' src/compositor/weston-output-capture.xml \
        > /notices/usr/share/doc/weston-output-capture/copyright \
    && grep -q 'Permission is hereby granted' /notices/usr/share/doc/weston-output-capture/copyright

FROM ffmpeg
COPY --from=build /display-capture /display-capture
COPY --from=build /notices /
# Fails the build when the program needs a library that the image doesn't have.
RUN ["/display-capture", "--help"]
ENTRYPOINT ["/display-capture"]
