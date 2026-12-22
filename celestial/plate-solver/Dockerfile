# Builds plate-solver, one static program on nothing else. The image has no
# star catalog, because Gaia's data doesn't allow commercial use. The pod
# that runs the server mounts one.
FROM rust AS build
WORKDIR /src

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

# crt-static links glibc into the program, from the static library that the
# rust image has, so the final image needs no loader and no library. glibc
# looks up host names and users through libraries that it loads at runtime,
# and the program looks up neither.
#
# CARGO_BUILD_TARGET names the machine that builds. With a target named,
# cargo leaves the flag out of the build scripts and the procedural macros,
# which it loads as shared libraries.
ENV RUSTFLAGS="-C target-feature=+crt-static"

# The source of celestial-solver with this component's patches, which cargo
# takes in place of the published crate.
COPY celestial-solver/ celestial-solver/
RUN bash celestial-solver/fetch.sh

# The manifests and empty sources come first, so a source edit reuses the
# layer with the compiled dependencies. --locked fails the build when
# Cargo.lock needs a change. rust-toolchain.toml stays out, because rustup
# would download the components that only the tests need.
COPY Cargo.toml Cargo.lock ./
RUN mkdir src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked

COPY src/ src/
COPY static-libc.sh /
COPY --from=notices cargo.sh /
# touch makes the sources newer than the empty ones, so cargo compiles them
# again. cargo.sh copies the license files of the standard library and of
# each linked crate. It runs in the same RUN as the build because a cache
# mount exists only during the RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs \
    && export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked \
    && cp "target/$CARGO_BUILD_TARGET/release/plate-solver" /plate-solver \
    && sh /cargo.sh /notices \
    && sh /src/celestial-solver/notices.sh /notices \
    && sh /static-libc.sh /notices

FROM scratch
COPY --from=build /plate-solver /plate-solver
COPY --from=build /notices /
# The operators that ask the server run as this user too.
USER 65534:65534
# Fails the build when the program needs a file that the image doesn't have.
RUN ["/plate-solver", "--help"]
ENTRYPOINT ["/plate-solver"]
