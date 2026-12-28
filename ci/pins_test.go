package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinsTree writes a repository in which every copy of each pin agrees,
// and returns its root. changes replaces or adds files.
func pinsTree(t *testing.T, changes map[string]string) string {
	t.Helper()
	tree := map[string]string{
		"toolchains/images.toml": "[build]\n" +
			"golang = \"golang:1.27.3-trixie@sha256:aaa\"\n" +
			"rust = \"rust:1.99.1-trixie@sha256:bbb\"\n" +
			"debian = \"debian:sid-slim@sha256:ccc\"\n" +
			"buildroot = \"registry.example/buildroot/base:1@sha256:ddd\"\n" +
			"[run]\n" +
			"curl = \"curlimages/curl:8.22.0\"\n" +
			"mosquitto = \"eclipse-mosquitto:2.0.22\"\n",
		"a/go.mod": "module a\n\ngo 1.27.3\n\nrequire (\n\tgithub.com/x/y v1.2.0\n\tgolang.org/x/sys v0.48.0 // indirect\n\tgithub.com/liken-sh/liken/kubernetes v0.0.0\n)\n\n" +
			"replace github.com/liken-sh/liken/kubernetes => ../kubernetes\n\ntool github.com/t/cover/v2\n\nrequire github.com/t/cover/v2 v2.19.0 // indirect\n",
		"b/go.mod":              "module b\n\ngo 1.27.3\n\nrequire github.com/x/y v1.2.0\nrequire golang.org/x/sys v0.47.0 // indirect\nrequire github.com/liken-sh/liken/kubernetes v0.0.0-20260101000000-abcdef\nreplace github.com/liken-sh/liken/kubernetes => ../kubernetes\nrequire github.com/t/cover/v2 v2.19.0 // indirect\ntool github.com/t/cover/v2\n",
		"a/rust-toolchain.toml": "[toolchain]\nchannel = \"1.99.1\"\n",
		"a/Cargo.toml": "[package]\nname = \"a\"\n[dependencies]\nserde = \"1.0.200\"\ntokio = { version = \"1.40\", features = [\"full\"] }\nlocal = { path = \"../local\" }\n" +
			"[dev-dependencies]\ntempfile = \"3.10\"\n[target.'cfg(unix)'.dependencies]\nlibc = \"0.2.150\"\n",
		"b/Cargo.toml":              "[workspace]\nmembers = [\"c\"]\n[workspace.dependencies]\nserde = { version = \"1.0.200\" }\ntokio = \"1.40\"\n",
		"b/c/Cargo.toml":            "[package]\nname = \"c\"\n[dependencies]\nserde = { workspace = true }\n[build-dependencies]\nlibc = \"0.2.150\"\n",
		"a/.pre-commit-config.yaml": "repos:\n  - repo: https://github.com/pre-commit/pre-commit-hooks\n    rev: v6.0.0\n    hooks:\n      - id: trailing-whitespace\n  - repo: local\n    hooks:\n      - id: gofmt\n",
		"b/.pre-commit-config.yaml": "repos:\n  - repo: https://github.com/pre-commit/pre-commit-hooks\n    rev: v6.0.0\n    hooks:\n      - id: end-of-file-fixer\n",
		"a/deploy/bus.yaml":         "spec:\n  containers:\n    - image: eclipse-mosquitto:2.0.22\n    - image: docker.io/curlimages/curl:8.22.0\n",
		"a/docs/guide.md":           "Run `kubectl run probe --image=curlimages/curl:8.22.0`, and build from\n`FROM debian:sid-slim`, or from `golang:1.27.3-trixie`.\n",
		"a/Makefile":                "probe:\n\tdocker run --rm docker.io/library/debian:sid-slim true\n",
		"a/probe_test.go":           "package a\n\nconst image = \"curlimages/curl:8.22.0\"\n",
		"a/src/lib.rs":              "const IMAGE: &str = \"eclipse-mosquitto:2.0.22\";\n",
		"a/Dockerfile": "FROM golang AS build\nFROM ${BASE} AS base\nFROM scratch\nCOPY --from=build /x /x\n" +
			"COPY --from=trust / /\nRUN --mount=type=bind,from=vulkan,target=/v true\n",
		"a/Dockerfile.cli": "FROM distroless\n",
		// References that checkPins must not report: an image of the
		// repository, flux's generated manifests, test data, a cache, a
		// checkout that .gitignore excludes, a notice file, a plan, a
		// test of ci, and image tags written as placeholders.
		"a/deploy/app.yaml":                  "image: ghcr.io/liken-sh/curl:1.0.0\n",
		"a/flux/gotk-components.yaml":        "image: curlimages/curl:7.0.0\n",
		"a/testdata/go.mod":                  "module t\n\ngo 1.20\n",
		"a/testdata/old.yaml":                "image: curlimages/curl:7.0.0\n",
		"a/.cache/go.mod":                    "module c\n\ngo 1.20\n",
		"a/.gitignore":                       "/download/\n",
		"a/download/.pre-commit-config.yaml": "repos:\n  - repo: https://github.com/pre-commit/pre-commit-hooks\n    rev: v4.0.1\n",
		"a/NOTICES.md":                       "mke2fs builds on `debian:bullseye`.\n",
		"a/plans/1-history.md":               "We ran `debian:12-slim` then.\n",
		"ci/dockerfile_test.go":              "package main\n\nconst f = \"FROM debian:trixie-slim\"\n",
		"a/docs/variables.md":                "Write `debian:${VERSION}` or `golang:<tag>`.\n",
		"toolchains/.pre-commit-config.yaml": "repos:\n  - repo: meta\n    hooks:\n      - id: check-hooks-apply\n",
		"a/layout/liken-thing-v1.xml":        "<protocol name=\"liken_thing_v1\"/>\n",
		"b/src/liken-thing-v1.xml":           "<protocol name=\"liken_thing_v1\"/>\n",
		"b/src/other-v1.xml":                 "<protocol name=\"other_v1\"/>\n",
		"lib/closure.sh":                     "collect() { :; }\n",
		"c/closure.sh":                       "collect() { :; }\n",
		"liken/userland/VERSION":             "abc\n",
		"liken/userland/fetch.sh":            "source \"$here/../../toolchains/pin.sh\"\ndeclare -A buildroot_sha256=(\n    [\"abc\"]=\"111\"\n    [\"old\"]=\"000\"\n)\ndeclare -A spdx_schema_sha256=(\n    [\"1.6.2\"]=\"333\"\n)\n",
		"liken/userland/latest.sh":           "source \"$here/../../toolchains/pin.sh\"\n",
		"fonts/pin.toml":                     "[a]\nversion = \"2026.12.01\"\nurl = \"https://raw.githubusercontent.com/notofonts/notofonts.github.io/noto-monthly-release-2026.12.01/a.ttf\"\nsha256 = \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"\npurl = \"pkg:github/notofonts/notofonts.github.io@noto-monthly-release-2026.12.01#a.ttf\"\nlicense = \"OFL-1.1\"\ntype = \"library\"\n",
		"fonts/latest.sh":                    "source \"$here/../toolchains/pin.sh\"\n",
		"brand/fonts/web/make.py":            "RELEASE = \"noto-monthly-release-2026.12.01\"\n",
		"d/Dockerfile":                       "FROM buildroot AS daemons\nARG BUILDROOT_COMMIT=abc\nARG BUILDROOT_SHA256=111\nARG SPDX_SCHEMA_VERSION=1.6.2\nARG SPDX_SCHEMA_SHA256=333\n",
		// A script that reads its image from images.toml passes, even
		// when a comment quotes an image reference.
		"a/models/push.sh": "# The image was ghcr.io/x/oras:v1@sha256:" + strings.Repeat("a", 64) + ".\n" +
			"oras_image=\"$(image_of oras)\"\n",
	}
	for name, text := range changes {
		tree[name] = text
	}
	root := writeTree(t, tree)
	for _, script := range []string{"liken/userland/latest.sh", "fonts/latest.sh"} {
		if err := os.Chmod(filepath.Join(root, script), 0o755); err != nil {
			t.Fatalf("making %s executable: %v", script, err)
		}
	}
	return root
}

func TestEverySharedPinHasOneVersion(t *testing.T) {
	findings, err := checkPins(pinsTree(t, nil))
	if err != nil {
		t.Fatalf("checking the pins of a consistent tree: %v", err)
	}
	if len(findings) > 0 {
		t.Errorf("a consistent tree has findings:\n%s, want none", strings.Join(findings, "\n"))
	}
}

func TestADriftedPinIsFound(t *testing.T) {
	cases := map[string]struct {
		file, text, wants string
	}{
		"a go directive": {"b/go.mod", "module b\n\ngo 1.27.2\n",
			"b/go.mod sets go 1.27.2, and the golang image in toolchains/images.toml is 1.27.3"},
		"a Rust toolchain": {"b/rust-toolchain.toml", "[toolchain]\nchannel = \"1.97.0\"\n",
			"b/rust-toolchain.toml sets Rust 1.97.0, and the rust image in toolchains/images.toml is 1.99.1"},
		"a Go module": {"b/go.mod", "module b\n\ngo 1.27.3\n\nrequire github.com/x/y v1.3.0\n",
			"the Go module github.com/x/y has 2 versions: v1.2.0 in a/go.mod; v1.3.0 in b/go.mod"},
		"a Go tool": {"b/go.mod", "module b\n\ngo 1.27.3\n\nrequire github.com/t/cover/v2 v2.18.0 // indirect\ntool github.com/t/cover/v2\n",
			"the Go module github.com/t/cover/v2 has 2 versions: v2.18.0 in b/go.mod; v2.19.0 in a/go.mod"},
		"a crate": {"b/Cargo.toml", "[workspace]\n[workspace.dependencies]\nserde = { version = \"1.0.201\" }\n",
			"the crate serde has 2 versions: 1.0.200 in a/Cargo.toml; 1.0.201 in b/Cargo.toml"},
		"a build crate": {"b/c/Cargo.toml", "[package]\nname = \"c\"\n[build-dependencies]\nlibc = \"0.2.151\"\n",
			"the crate libc has 2 versions: 0.2.150 in a/Cargo.toml; 0.2.151 in b/c/Cargo.toml"},
		"a hook": {"b/.pre-commit-config.yaml", "repos:\n  - repo: https://github.com/pre-commit/pre-commit-hooks\n    rev: v5.0.0\n    hooks:\n      - id: end-of-file-fixer\n",
			"the hook repository https://github.com/pre-commit/pre-commit-hooks has 2 versions: v5.0.0 in b/.pre-commit-config.yaml; v6.0.0 in a/.pre-commit-config.yaml"},
		"a run image in a manifest": {"a/deploy/bus.yaml", "image: eclipse-mosquitto:2\n",
			"a/deploy/bus.yaml:1 refers to eclipse-mosquitto:2, and toolchains/images.toml has eclipse-mosquitto:2.0.22"},
		"a build image in a guide": {"a/docs/guide.md", "Start from `debian:12-slim`.\n",
			"a/docs/guide.md:1 refers to debian:12-slim, and toolchains/images.toml has debian:sid-slim"},
		"a Docker Hub image by its full name": {"a/Makefile", "probe:\n\tdocker run docker.io/library/debian:trixie-slim\n",
			"a/Makefile:2 refers to docker.io/library/debian:trixie-slim, and toolchains/images.toml has debian:sid-slim"},
		"an image in a skill": {"a/skills/probe/SKILL.md", "kubectl run --image=curlimages/curl:8.5.0.\n",
			"a/skills/probe/SKILL.md:1 refers to curlimages/curl:8.5.0, and toolchains/images.toml has curlimages/curl:8.22.0"},
		"an image in a Go test": {"a/probe_test.go", "package a\n\nconst image = \"curlimages/curl:8.5.0\"\n",
			"a/probe_test.go:3 refers to curlimages/curl:8.5.0"},
		"an image in a Rust file": {"a/src/lib.rs", "const IMAGE: &str = \"eclipse-mosquitto:2\";\n",
			"a/src/lib.rs:1 refers to eclipse-mosquitto:2,"},
		"an outside image in a FROM line": {"a/Dockerfile", "FROM ubuntu:24.04@sha256:abc AS build\n",
			"a/Dockerfile builds from ubuntu:24.04@sha256:abc, which is not a key of toolchains/images.toml"},
		"an outside image in a COPY --from": {"a/Dockerfile.cli", "FROM distroless\nCOPY --from=docker.io/library/busybox:1 /bin/sh /sh\n",
			"a/Dockerfile.cli builds from docker.io/library/busybox:1,"},
		"an outside image in a mount": {"a/Dockerfile", "FROM scratch\nRUN --mount=type=bind,from=alpine@sha256:abc,target=/a true\n",
			"a/Dockerfile builds from alpine@sha256:abc,"},
		"an outside image by digest in a script": {"a/models/push.sh",
			"oras_image=ghcr.io/oras-project/oras:v1.3.4@sha256:" + strings.Repeat("a", 64) + "\n",
			"a/models/push.sh:1 refers to ghcr.io/oras-project/oras:v1.3.4@sha256:" + strings.Repeat("a", 64) + ", which is not read from toolchains/images.toml. Add the image there and read it with image_of"},
		"a bare image by digest in a script": {"a/run.sh",
			"docker run --rm \"alpine@sha256:" + strings.Repeat("b", 64) + "\" true\n",
			"a/run.sh:1 refers to alpine@sha256:" + strings.Repeat("b", 64) + ", which is not read from"},
		"a copy of a protocol": {"b/src/liken-thing-v1.xml", "<protocol name=\"liken_thing_v1\" version=\"2\"/>\n",
			"the Wayland protocol liken-thing-v1.xml has 2 versions:"},
		"a copy of the closure library": {"c/closure.sh", "collect() { true; }\n",
			"the closure library closure.sh has 2 versions:"},
		"a buildroot commit in a Dockerfile": {"d/Dockerfile", "FROM buildroot AS daemons\nARG BUILDROOT_COMMIT=old\nARG BUILDROOT_SHA256=000\n",
			"the buildroot pin buildroot has 2 versions: abc sha256:111 in liken/userland/VERSION; old sha256:000 in d/Dockerfile"},
		"a buildroot digest in a Dockerfile": {"d/Dockerfile", "FROM buildroot AS daemons\nARG BUILDROOT_COMMIT=abc\nARG BUILDROOT_SHA256=222\n",
			"the buildroot pin buildroot has 2 versions: abc sha256:111 in liken/userland/VERSION; abc sha256:222 in d/Dockerfile"},
		"a Noto release": {"fonts/pin.toml", "[a]\nversion = \"2027.01.01\"\nurl = \"https://raw.githubusercontent.com/notofonts/notofonts.github.io/noto-monthly-release-2027.01.01/a.ttf\"\nsha256 = \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"\npurl = \"pkg:github/notofonts/notofonts.github.io@noto-monthly-release-2027.01.01#a.ttf\"\nlicense = \"OFL-1.1\"\ntype = \"library\"\n",
			"the font release noto has 2 versions: 2026.12.01 in brand/fonts/web/make.py; 2027.01.01 in fonts/pin.toml"},
		"an SPDX schema digest in a Dockerfile": {"d/Dockerfile", "FROM buildroot AS daemons\nARG BUILDROOT_COMMIT=abc\nARG BUILDROOT_SHA256=111\nARG SPDX_SCHEMA_VERSION=1.6.2\nARG SPDX_SCHEMA_SHA256=444\n",
			"d/Dockerfile fetches the SPDX schema 1.6.2 by sha256:444, and the spdx_schema_sha256 table of liken/userland/fetch.sh pins sha256:333"},
		"an SPDX schema that userland does not pin": {"d/Dockerfile", "FROM buildroot AS daemons\nARG BUILDROOT_COMMIT=abc\nARG BUILDROOT_SHA256=111\nARG SPDX_SCHEMA_VERSION=1.7.0\nARG SPDX_SCHEMA_SHA256=333\n",
			"d/Dockerfile fetches the SPDX schema 1.7.0 by sha256:333, and the spdx_schema_sha256 table of liken/userland/fetch.sh pins sha256:"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			findings, err := checkPins(pinsTree(t, map[string]string{c.file: c.text}))
			if err != nil {
				t.Fatalf("checking the pins: %v", err)
			}
			if !strings.Contains(strings.Join(findings, "\n"), c.wants) {
				t.Errorf("the findings are:\n%s\nwant one with %q", strings.Join(findings, "\n"), c.wants)
			}
		})
	}
}

func TestThePinsCommandFailsOnDrift(t *testing.T) {
	cases := map[string]struct {
		changes map[string]string
		fails   bool
	}{
		"a tree with one version of each pin": {nil, false},
		"a tree with a drifted pin":           {map[string]string{"b/go.mod": "module b\n\ngo 1.26.0\n"}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := pinsTree(t, c.changes)
			w := newFakeEnv(t, &fakeRegistry{})
			if err := w.run([]string{"pins", "-root", root}); (err != nil) != c.fails {
				t.Errorf("the pins command returned %v, want failure = %v", err, c.fails)
			}
		})
	}
}

func TestAPinFileThatDoesNotParseIsAnError(t *testing.T) {
	for _, file := range []string{"a/Cargo.toml", "a/rust-toolchain.toml", "a/.pre-commit-config.yaml", "toolchains/images.toml"} {
		t.Run(file, func(t *testing.T) {
			if _, err := checkPins(pinsTree(t, map[string]string{file: "[[[\n  - :\n"})); err == nil || !strings.Contains(err.Error(), file) {
				t.Errorf("checking an unparsable %s returned %v, want an error that names the file", file, err)
			}
		})
	}
}
