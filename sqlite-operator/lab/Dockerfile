# The scripts of the lab make files that only their owner can read, and the
# writer runs as another user.
FROM scratch AS writer
COPY --chmod=755 workload /workload
ENTRYPOINT ["/workload"]

# debian is a build context. images.sh sets it to the image that
# toolchains/images.toml pins.
FROM debian AS instruments
RUN apt-get update && apt-get install -y --no-install-recommends util-linux mount coreutils tar
COPY workload /workload
ENTRYPOINT ["/workload"]
