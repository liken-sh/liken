# Pins with a manual step

Each of these scripts needs a step that no section of the skill gives.

- **`liken/dev-cluster/firmware/capsule/latest.sh`** reports edk2
  and the Ubuntu snapshot of the builder of the lab's capsule
  firmware. Each move changes the compiler that builds the firmware,
  so the script has no `--bump`. Edit `build.sh` or the `Dockerfile`
  by hand, and boot the lab with `FIRMWARE=capsule`. Do the same
  after a move of the `ubuntu` entry of `toolchains/images.toml`.
- **`liken/releases/sbom/schema/latest.sh`** writes the CycloneDX
  schema files that the SBOM of the OS release is checked against. A
  new minor version changes the `specVersion` that the SBOM declares,
  so run `make -C liken test-go` after the bump.
- **`liken/verify/latest.sh`** writes Sigstore's trusted root, which
  `liken verify` and `liken sbom` check every signature against. The
  bump reads the root through Sigstore's TUF repository with the
  pinned cosign, so it needs docker. Read its diff for each key that
  was added or removed.
- **`celestial/star-catalog/latest.sh`** downloads three star catalogs,
  8.7 GB, to compute their digests. For a new Gaia release, it stops
  until you write the new links into `pin.toml` and the `Dockerfile`.
  After the bump, compare `data/NOTICE` and the sizes in `README.md`
  with upstream's documentation.
- **`fonts/latest.sh`** prints the name of each new Noto family that is
  not a sans, and does not add it. Decide whether it is the only font of
  its script. Then add its entry to `fonts/pin.toml`, or add its name to
  `skipped` in the script. The bump stops when the key of Unifont's
  maintainer has expired, and the comment at the top of the script says
  where to get it again.
