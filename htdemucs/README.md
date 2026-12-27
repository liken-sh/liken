# htdemucs

A model can split a song into its parts, so that a player takes their
own part out and plays it. This image has the weights of one such
model, `htdemucs_6s` of Meta's [Demucs
project](https://github.com/facebookresearch/demucs), in ONNX form. It
splits a song into drums, bass, vocals, guitar, piano, and the rest.

The model in the image is the published ONNX file with its constants
folded by ONNX Runtime, so that it loads in seconds. The weights were
not trained or quantized further.

The image has files and no program. A Kubernetes pod mounts it as a
volume and runs the model with its own code. The image is apart from
all code, so a new version of a program downloads no weights again.

## The files

| File | What it is |
|---|---|
| `/htdemucs_6s.onnx` | The model and its weights, 285 MB |
| `/model.json` | How to run them |
| `/NOTICE` | Where the weights came from |
| `/LICENSE` | The MIT license of Demucs |

## Mount it in a pod

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: splitter
spec:
  containers:
    - name: splitter
      image: registry.example.org/my-splitter:1.0
      args: ["--model", "/model"]
      volumeMounts:
        - name: model
          mountPath: /model
          readOnly: true
  volumes:
    - name: model
      image:
        reference: ghcr.io/liken-sh/htdemucs-6s:6s.20260521-1
        pullPolicy: IfNotPresent
```

This needs a cluster that supports [image
volumes](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/),
which are stable since Kubernetes 1.36. The image is built for
`linux/amd64`. A published tag never changes.

## model.json

A program reads this file to learn what the model takes and what it
gives. To use another model, put its weights and a file like this one
in an image of your own.

```json
{ "name": "htdemucs_6s", "format": "onnx", "file": "htdemucs_6s.onnx",
  "sampleRate": 44100, "window": 343980,
  "parts": [ {"name": "drums", "key": "d"}, {"name": "bass", "key": "b"} ] }
```

| Field | Meaning |
|---|---|
| `name` | The model's name, which a program shows |
| `format` | The format of the weights: `onnx` |
| `file` | The weights, in the same directory |
| `sampleRate` | The sample rate of the audio that the model takes and gives, in Hz |
| `window` | The number of samples of each channel that one run takes |
| `parts` | The parts, in the order of the model's output. `name` is what a person sees, and `key` is the key that takes the part out |

The ONNX model of this image takes `mix`, a float32 tensor of shape
`(1, 2, window)`: two channels of audio between -1 and 1. It gives a
tensor of shape `(1, parts, 2, window)`, here `(1, 6, 2, 343980)`.

## Verify the image

CI signs the image with [cosign](https://docs.sigstore.dev/), with the
identity of this component's workflow. Resolve the tag to a digest, and
check the signature of that digest:

```sh
image=ghcr.io/liken-sh/htdemucs-6s
digest="$(docker buildx imagetools inspect "$image:6s.20260521-1" --format '{{ .Manifest.Digest }}')"
cosign verify "$image@$digest" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/liken-sh/liken/\.github/workflows/component-htdemucs\.yaml@refs/(heads/main|tags/[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9]{3})$'
```

The image also has an SBOM, which lists the weights with their source,
digest, and license (the published file, not the folded one), and the provenance of its build. Read them through
the digest that you verified:

```sh
docker buildx imagetools inspect "$image@$digest" --format '{{ json .SBOM }}'
docker buildx imagetools inspect "$image@$digest" --format '{{ json .Provenance }}'
docker buildx imagetools inspect "$image@$digest" --format '{{ json .Image.Config.Labels }}'
```

The labels `sh.liken.upstream.*` name the model, the converter's
repository and commit, the URL of the published file, and the version
of ONNX Runtime that folded it.

To check the model itself, compare its SHA-256 with the `Image SHA-256`
in `/NOTICE`:

```sh
id="$(docker create "$image@$digest" /none)"
docker cp "$id:/htdemucs_6s.onnx" - | tar -xO | sha256sum
docker rm "$id"
```

## The license

Meta's Demucs project trained the model, and
[StemSplitio](https://huggingface.co/StemSplitio/htdemucs-6s-onnx)
converted it to ONNX. Both publish it under the MIT license by their
own statements. Demucs's README says "Demucs is released under the MIT
license", and the converter's page says "This repo is MIT-licensed,
matching the original HT-Demucs". The model was trained on MUSDB18-HQ
and 800 more songs, and
[MUSDB18](https://sigsep.github.io/datasets/musdb.html) has terms of its
own for its data. [`data/NOTICE`](data/NOTICE), which is `/NOTICE` in
the image, has the links.

## How the image is built

[`plans/00-design.md`](plans/00-design.md) explains the build.
`latest.sh` reports whether the converter has changed the file, and
whether PyPI has a newer ONNX Runtime.

To fold the published file yourself, run [`fold.py`](fold.py) with the
ONNX Runtime that `/NOTICE` names:

```sh
python3 fold.py htdemucs_6s.onnx folded.onnx
```

The build files are MIT. See [LICENSE](LICENSE).
