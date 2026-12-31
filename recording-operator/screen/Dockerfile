# The image of `studio-screen`, on the vulkan base with the Vulkan loader,
# the Intel and AMD drivers, and the Wayland and keyboard libraries that
# winit opens by name at run time.

FROM rust AS build
WORKDIR /src

# The manifests come before the sources, so a source edit reuses the
# cached dependency layer. liken-iced and screen-contract are path
# dependencies outside this directory, and they have the same path relative
# to /src here.
COPY Cargo.toml Cargo.lock rust-toolchain.toml ./
COPY --from=brand iced/Cargo.toml iced/Cargo.lock /brand/iced/
COPY --from=screen-contract Cargo.toml /screen-contract/

# Empty stub sources let cargo build every dependency before the real
# sources are copied. The tests that Cargo.toml names aren't in the build
# context, and cargo needs their paths to exist.
RUN mkdir -p src tests/examples /brand/iced/src /screen-contract/src \
    && echo 'fn main() {}' > src/main.rs \
    && : > src/lib.rs \
    && : > tests/examples/main.rs \
    && : > tests/window.rs \
    && : > /brand/iced/src/lib.rs \
    && : > /screen-contract/src/lib.rs

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image. The stub build
# runs through it too, so the dependencies compile once.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

# --no-default-features leaves out the `capture` feature and its PNG
# encoder, because the operator passes no flags. `make test` checks both
# builds.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    cargo auditable build --release --locked --no-default-features

COPY src/ src/
# The two brand files that liken-iced parses, and the fonts it embeds.
COPY --from=brand iced/src/ /brand/iced/src/
COPY --from=brand liken.svg liken.css /brand/
COPY --from=brand fonts/ /brand/fonts/
COPY --from=screen-contract src/ /screen-contract/src/
COPY --from=notices cargo.sh /
# touch makes the sources of the three crates newer than the stub build, so
# cargo compiles them again. cargo.sh copies the license files of the
# standard library and of each linked crate. It needs the registry cache,
# which exists only during a RUN that mounts it.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs /brand/iced/src/*.rs /screen-contract/src/*.rs \
    && cargo auditable build --release --locked --no-default-features \
    && sh /cargo.sh /notices --no-default-features

FROM vulkan

# The fonts that draw what the brand's embedded font does not have, such as
# Japanese, Arabic, and emoji. The copy is the first layer over the base, so
# the images that do the same share one layer on a node.
COPY --link --from=fonts / /

COPY --from=build /src/target/release/studio-screen /studio-screen
COPY --from=build /notices /
# The SIL Open Font License requires the license to ship with the embedded
# faces.
COPY --from=brand fonts/LICENSE.md /usr/share/doc/noto-sans/LICENSE.md

# The user of the pod that recording-operator creates.
USER 1000:1000

# --help opens no window, so this proves that the linked libraries resolve
# and the process starts. It doesn't prove that the libraries that the
# toolkit opens at run time load. The image has no shell, so the exec form
# is needed.
RUN ["/studio-screen", "--help"]

ENTRYPOINT ["/studio-screen"]
