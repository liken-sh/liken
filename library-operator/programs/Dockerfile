# Builds the programs of the pods and the Jobs that library-operator creates, one
# static binary with a mode for each. The operator writes the mode into a pod.
FROM rust AS build

# cargo-auditable records the crate graph in the binary's `.dep-v0`
# section, so syft and Trivy list the crates of the image.
COPY --from=toolchains pin.sh /toolchains/
COPY --from=toolchains cargo-auditable/fetch.sh /toolchains/cargo-auditable/
RUN bash /toolchains/cargo-auditable/fetch.sh /usr/local/cargo/bin

# crt-static links glibc into the program, from the static library that the
# rust image has, so the final image needs no loader and no library. glibc
# finds the address of a host name without a library too, from the
# /etc/resolv.conf and the /etc/hosts that the kubelet writes.
#
# CARGO_BUILD_TARGET names the machine that builds. With a target named,
# cargo leaves the flag out of the build scripts and the procedural macros,
# which it loads as shared libraries.
ENV RUSTFLAGS="-C target-feature=+crt-static"

# The manifests and empty sources come first, so a source edit reuses the
# layer with the compiled dependencies. --locked fails the build when
# Cargo.lock needs a change. rust-toolchain.toml stays out, because rustup
# would download the components that only the tests need. The crates of this
# repository are path dependencies outside this directory, and have the same
# paths relative to this one here. cargo wants the manifest of a crate that
# only the tests use, such as sqlite-clienttest.
WORKDIR /src/library-operator/programs
COPY Cargo.toml Cargo.lock ./
COPY --from=container Cargo.toml ../container/
COPY --from=nfo Cargo.toml ../nfo/
COPY --from=progress Cargo.toml ../progress/
COPY --from=volume Cargo.toml ../volume/
COPY --from=work Cargo.toml ../work/
COPY --from=mqtt-client Cargo.toml /src/mqtt-client/
COPY --from=progress-clock Cargo.toml /src/progress-clock/
COPY --from=sqlite-client Cargo.toml /src/sqlite-operator/client/
COPY --from=sqlite-client clienttest/Cargo.toml /src/sqlite-operator/client/clienttest/
RUN for crate in . ../container ../nfo ../progress ../volume ../work /src/mqtt-client /src/progress-clock \
        /src/sqlite-operator/client /src/sqlite-operator/client/clienttest; do \
        mkdir "$crate/src" && : > "$crate/src/lib.rs" || exit 1; \
    done \
    && echo 'fn main() {}' > src/main.rs
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" \
    && cargo auditable build --release --locked

COPY src/ src/
# The program has these tables of languages in it.
COPY testdata/language/ testdata/language/
COPY --from=container src/ ../container/src/
COPY --from=nfo src/ ../nfo/src/
COPY --from=progress src/ ../progress/src/
COPY --from=volume src/ ../volume/src/
COPY --from=work src/ ../work/src/
COPY --from=mqtt-client src/ /src/mqtt-client/src/
COPY --from=progress-clock src/ /src/progress-clock/src/
COPY --from=sqlite-client src/ /src/sqlite-operator/client/src/
COPY static-libc.sh /
COPY --from=notices cargo.sh /
# touch makes the sources newer than the empty ones, so cargo compiles them
# again. cargo.sh copies the license files of the standard library and of
# each linked crate. It runs in the same RUN as the build because a cache
# mount exists only during the RUN that mounts it. The decoder of the sheets is
# a port of a part of Go, so the license of Go goes with it.
#
# The program gives its version to a metadata provider that asks its clients
# for one.
ARG VERSION=dev
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    touch src/main.rs src/lib.rs ../container/src/lib.rs ../nfo/src/lib.rs ../progress/src/lib.rs ../volume/src/lib.rs ../work/src/lib.rs \
        /src/mqtt-client/src/lib.rs /src/progress-clock/src/lib.rs /src/sqlite-operator/client/src/lib.rs \
    && export CARGO_BUILD_TARGET="$(rustc --print host-tuple)" LIBRARY_PROGRAMS_VERSION="$VERSION" \
    && cargo auditable build --release --locked \
    && cp "target/$CARGO_BUILD_TARGET/release/library-operator-programs" /library-operator-programs \
    && sh /cargo.sh /notices \
    && install -D -m 644 src/facts/color/jpeg/LICENSE-go /notices/usr/share/doc/go/LICENSE \
    && sh /static-libc.sh /notices

FROM scratch
COPY --from=build /library-operator-programs /library-operator-programs
COPY --from=build /notices /
# The CA bundle that the HTTPS requests trust, with its notice.
COPY --from=trust / /
# Fails the build when the program needs a file that the image doesn't have.
RUN ["/library-operator-programs", "--help"]
ENTRYPOINT ["/library-operator-programs"]
