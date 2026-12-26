---
name: listen
description: "Record the sound of a Sink or a Source with the kubectl liken audio capture command, or over HTTP with kubectl and curl, and save it as WAV, FLAC, or Opus. Use to hear what a speaker plays or what a microphone records."
---

This skill is the guide at https://liken.sh/audio/docs/guides/listen/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Listen to what a speaker plays

This guide shows how to record a fixed span of what a speaker plays
or what a microphone records, and save it as a WAV, FLAC, or Ogg
Opus file. You need the operator [installed](https://liken.sh/audio/docs/guides/install/)
on your [`liken`](https://liken.sh/docs/) cluster and a connected
[`Sink`](https://liken.sh/audio/docs/reference/sinks/) or
[`Source`](https://liken.sh/audio/docs/reference/sources/).

`audio-api` serves the recordings. It is a `Deployment` in
`liken-system` that finds the node of the endpoint and forwards the
request to it. The capture pod of the `audio-capture` `DaemonSet` on
that node reads the sound from PipeWire and streams it back. Neither
component stores the sound. The [API reference](https://liken.sh/audio/docs/reference/api/)
describes every route and response.

## The `kubectl liken audio capture` command

The simplest way to record is the `kubectl liken audio` plugin.
`liken plugins sync <deployment-dir>` installs it, as
[Install the plugins](https://liken.sh/docs/reference/cli/#install-the-plugins)
describes. `kubectl liken audio capture` writes the sound of a `Sink`
to stdout as WAV, so one command saves a file or plays the sound
through a pipe:

    kubectl liken audio capture kitchen-pci-0000-00-1f-3-hdmi-0 > kitchen.wav
    kubectl liken audio capture kitchen-pci-0000-00-1f-3-hdmi-0 | mpv -

`--format flac` and `--format opus` write those formats instead.
`--source` records a `Source`, a microphone, in place of a `Sink`.
`Sink` and `Source` are cluster-scoped, so the command takes no
namespace.

The command compares its own version with the operator's. When they
differ, it prints a warning on stderr that tells you to run
`kubectl liken plugins sync <deployment-dir>`. The recording still
runs. `--force` hides the warning. `--version` prints the version of
the command and exits.

The command authenticates with the client certificate in your
kubeconfig, which is the identity `kubectl` uses. It needs only the
RBAC grant that step 1 below describes. It opens its own port-forward to `audio-api`
and reads the stream through it, so it needs no route into the
cluster and works from a laptop.

The endpoint argument completes to the names that the cluster
reports. `kubectl` loads the plugin's completion on its own, so
`kubectl liken audio capture <TAB>` lists the `Sink`s. To complete a
direct call to `kubectl-liken-audio`, load the script with
`source <(kubectl liken audio completion bash)`.

The numbered steps below describe the HTTP interface that the command
calls. Use it from an application in the cluster, or when you need
the `t=` parameter to choose a time range.

## 1. Who may listen

You can authenticate with a client certificate or with a Bearer
token. The API checks for a certificate first and then for a token,
in the same order as the Kubernetes API server. The API accepts a
client certificate from these certificate authorities:

* **The cluster's certificate authority**, which signs the client
  certificate in your kubeconfig.
* **`audio-api`'s own signer, `audio.liken.sh/api`**, which signs a
  leaf for a pod whose `ServiceAccount` is bound to the `ClusterRole`
  `audio-api-client`.
* **`media-operator`'s signer, `media.liken.sh/api`**, which signs the
  leaf that `media-api` presents when it records the sound of a
  `Player`.

If your connection presents a client certificate signed by the
cluster's certificate authority, the API takes the certificate's
subject as your identity: the common name is your user name, and the
organization values are your groups. The credentials in your
kubeconfig identify you here as they identify you to `kubectl`. The
TLS handshake fails for a certificate from any other authority.

A leaf of a signer names a `ServiceAccount` in its URI, as
`spiffe://audio.liken.sh/ns/<namespace>/sa/<name>`. The API takes the
same identity that the `ServiceAccount`'s token gives:
the user `system:serviceaccount:<namespace>:<name>`, and the groups
`system:serviceaccounts`, `system:serviceaccounts:<namespace>`, and
`system:authenticated`. So the RBAC bindings of the `ServiceAccount`
apply.

If you present no certificate, send a Bearer token. The API verifies
it with a `TokenReview` that requires the audience `audio-api`. A
pod's ordinary API server token does not have that audience, so the
API rejects it.

After it identifies you, the API sends a `SubjectAccessReview` for the
verb `get` on `sinks/audio` or `sources/audio` in the group
`audio.liken.sh`. The review names the object and has an empty
namespace, because both kinds are cluster-scoped. Every route
authorizes the request before it reads anything, so a 403 does not
show whether a name exists.

The operator ships the `ClusterRole` `audio-capture-viewer` for a
cluster owner to bind. It grants `get` on `sinks` and `sources`, for
the routes that return information about an endpoint, and on
`sinks/audio` and `sources/audio`, for the recordings. It also grants
`get` and `list` on `clustertrustbundles`, so that
`kubectl liken audio` can read the API's certificate authority. To
read your
own subject from your kubeconfig:

    kubectl config view --raw --minify \
      -o jsonpath='{.users[0].user.client-certificate-data}' \
      | base64 -d | openssl x509 -noout -subject

Then bind the role to the common name that the command printed:

    apiVersion: rbac.authorization.k8s.io/v1
    kind: ClusterRoleBinding
    metadata:
      name: audio-listener
    roleRef:
      apiGroup: rbac.authorization.k8s.io
      kind: ClusterRole
      name: audio-capture-viewer
    subjects:
      - kind: User
        name: <the common name>

To bind a group instead, use `kind: Group` with one of the
certificate's organization values as the name.

An application gets the grant through its `ServiceAccount`:

    apiVersion: v1
    kind: ServiceAccount
    metadata:
      name: audio-listener
      namespace: default
    ---
    apiVersion: rbac.authorization.k8s.io/v1
    kind: ClusterRoleBinding
    metadata:
      name: audio-listener
    roleRef:
      apiGroup: rbac.authorization.k8s.io
      kind: ClusterRole
      name: audio-capture-viewer
    subjects:
      - kind: ServiceAccount
        name: audio-listener
        namespace: default

Because the recordings are subresources, you can write a narrower
rule. A rule with `resources: [sinks/audio]` and a `resourceNames`
list grants the sound of the named speakers and nothing else, not
even the information route for the same endpoint. A role that grants
`resources: ["*"]` in `audio.liken.sh` already includes every
recording, and so does `cluster-admin`.

## 2. Reach the API

`audio-api` is a `ClusterIP` `Service` at
`https://audio-api.liken-system.svc`. It serves HTTPS with a leaf
of its own signer, `audio.liken.sh/api`. The signer publishes its
certificate authority as a `ClusterTrustBundle` with the label
`audio.liken.sh/api-ca: "true"`, and a pod in any namespace can mount
it with a `clusterTrustBundle` projection.

`audio-api` accepts TLS 1.3 only, with the hybrid post-quantum key
exchange groups only, and its certificate authority signs with
ML-DSA-87. So your client needs OpenSSL 3.5 or later, or another TLS
library that supports `X25519MLKEM768` and ML-DSA. A client without
them fails the handshake.
[The API's certificates](https://liken.sh/audio/docs/guides/install/#the-apis-certificates)
in the install guide shows how to accept an older client.

A port-forward is one TCP connection through the API server. It
works for a short recording, and the [recipe](https://liken.sh/audio/docs/reference/api/#examples)
in the API reference uses one. For a long recording, read from a pod
on the cluster network, as the rest of this guide does.

Put your client certificate and its key in a `Secret` for the pod to
mount:

    kubectl config view --raw --minify \
      -o jsonpath='{.users[0].user.client-certificate-data}' | base64 -d > client.crt
    kubectl config view --raw --minify \
      -o jsonpath='{.users[0].user.client-key-data}' | base64 -d > client.key
    kubectl -n default create secret tls audio-client \
      --cert client.crt --key client.key

Write the pod to `listen-pod.yaml`:

    apiVersion: v1
    kind: Pod
    metadata:
      name: listen
      namespace: default
    spec:
      restartPolicy: Never
      containers:
        - name: curl
          image: curlimages/curl:8.24.0
          command: [sleep, "3600"]
          volumeMounts:
            - name: ca
              mountPath: /ca
              readOnly: true
            - name: client
              mountPath: /client
              readOnly: true
      volumes:
        - name: ca
          projected:
            sources:
              - clusterTrustBundle:
                  signerName: audio.liken.sh/api
                  labelSelector:
                    matchLabels: {audio.liken.sh/api-ca: "true"}
                  path: ca.crt
        - name: client
          secret:
            secretName: audio-client

A volume can read a `Secret` only from the pod's own namespace, so the
pod and the `Secret` are both in `default`. The kubelet writes
`ca.crt` again when the certificate authority rotates. The pod sleeps
for an hour and then exits, so it does not keep running if you forget
it.

    kubectl apply -f listen-pod.yaml
    kubectl -n default wait --for=condition=Ready pod/listen --timeout 60s

An application needs no `Secret`. It runs as the `ServiceAccount`
that you bound in step 1, and presents a leaf of the signer
`audio.liken.sh/api`. Bind that `ServiceAccount` to the `ClusterRole`
`audio-api-client` too, so that the signer signs its leaf, and
project the signer beside the certificate authority:

    volumes:
      - name: certificate
        projected:
          sources:
            - podCertificate:
                signerName: audio.liken.sh/api
                keyType: ECDSAP384
                maxExpirationSeconds: 604800
                credentialBundlePath: credentials.pem
            - clusterTrustBundle:
                signerName: audio.liken.sh/api
                labelSelector:
                  matchLabels: {audio.liken.sh/api-ca: "true"}
                path: ca.crt

The kubelet writes the key and the leaf into one file, and replaces it
before the leaf expires. A Go client loads that file as its client
certificate. `maxExpirationSeconds` is the `CERTIFICATE_LIFETIME` of
`audio-api`, 168 hours by default. The pod does not start until
`audio-api` has signed the leaf. When the signer refuses the request,
the `PodCertificateRequest` ends `Denied`, and its reason
`NotPermitted` says that the binding is missing.

`audio-api` signs its CA with ML-DSA-87 by default, and that CA
signs the leaf of a pod. Go 1.27 leaves ML-DSA out of the
`signature_algorithms_cert` list of a `CertificateRequest` on purpose,
to work around non-compliant middleboxes
([go.dev/issue/82536](https://go.dev/issue/82536)). RFC 8446 section
4.4.2.3 requires a client to send only a chain whose signatures the
server listed, so a client that uses OpenSSL, such as `curl` or Python,
sends an empty `Certificate` message, and `audio-api` answers 401. A Go
client does not check the list, so it can present the leaf. A client
that is not written in Go authenticates with a bearer token instead.
To make the leaf work for every client, set `CA_KEY_TYPE` of `audio-api`
to `ECDSAP384`. The signer then starts a rotation to a CA of that
type, and it signs the leaf of each pod.

An application sends a token in an `Authorization: Bearer` header.
It mounts a token for the audience `audio-api`:

    volumes:
      - name: token
        projected:
          sources:
            - serviceAccountToken:
                audience: audio-api
                expirationSeconds: 3600
                path: token

`curl` in the pod reads the token from that file:

    curl --cacert /ca/ca.crt \
      -H "Authorization: Bearer $(cat /token/token)" \
      -o /tmp/speaker.wav \
      'https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0/audio.wav?t=0,5'

## 3. Record from an endpoint

List the endpoints and pick one:

    kubectl get sinks
    kubectl get sources

Each command below runs in the pod from step 2 and writes its file in
the pod. `--fail-with-body` makes `curl` exit with an error status
when the request fails and still write the error document, which
step 4 reads.

Five seconds of a speaker as PCM in a RIFF WAVE stream:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      -o /tmp/speaker.wav \
      'https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0/audio.wav?t=0,5'

Thirty seconds of the same speaker as FLAC:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      -o /tmp/speaker.flac \
      'https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0/audio.flac?t=0,30'

The same thirty seconds as Ogg Opus at 96 kbit/s per channel:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      -o /tmp/speaker.opus \
      'https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0/audio.opus?bitrate=96&t=0,30'

Ten seconds of a microphone as WAV:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      -o /tmp/microphone.wav \
      'https://audio-api.liken-system.svc/v1/audio/sources/kitchen-usb-0573-1573-a34004801402-usb-audio-capture/audio.wav?t=0,10'

Two seconds that start five seconds after the request, which skips a fade-in:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      -o /tmp/later.wav \
      'https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0/audio.wav?t=5,7'

### The query parameters

| Parameter | What it does |
| --- | --- |
| `t=` | A W3C Media Fragments time range in seconds, written `t=begin,end`, `t=begin`, or `t=,end`. The range includes `begin` and excludes `end`. Zero is the moment the capture pod accepts the request, so `t=5,7` discards five seconds and then records two. A begin over 60 seconds returns 400. Without an end, or without `t=`, the recording continues until you close the connection, so always give an end when you save a file. |
| `bitrate=` | The Opus bitrate in kbit/s per channel, from 6 to 256. When you omit it, `opusenc` picks a bitrate from the sample rate. A bitrate on WAV or FLAC returns 400. |

The path extension chooses the format: `.wav`, `.flac`, or `.opus`.
For a path with no extension, the API uses the `Accept` header, and it
returns `audio/wav` when the request has none.

## 4. Check what you recorded

Copy a file out of the pod and read it with `ffprobe`:

    kubectl -n default cp listen:/tmp/speaker.flac speaker.flac
    ffprobe speaker.flac

The sample rate and the channel count of the file match what the
information route of the endpoint reports:

    kubectl -n default exec listen -- curl -sS --fail-with-body \
      --cacert /ca/ca.crt --cert /client/tls.crt --key /client/tls.key \
      https://audio-api.liken-system.svc/v1/audio/sinks/kitchen-pci-0000-00-1f-3-hdmi-0

In a recording of a `Source`, channel 1 is input 1 of the interface,
channel 2 is input 2, and so on, for an interface of any size.

A WAV or Opus file reports the `t=` range as its duration. A FLAC file
reports no duration, because the encoder writes the header before the
recording ends. To measure it, decode the file:

    ffmpeg -i speaker.flac -f null -

When a recording starts to send sound, `audio-api` posts a
`Captured` `Event` on the `Sink` or the `Source` that names who
recorded and in which format. `Sink` and `Source` are cluster-scoped,
so their `Event`s are in the `default` namespace:

    kubectl get events --field-selector reason=Captured

`kubectl describe sink` shows the same `Event`s for one speaker.

A recording of a speaker that plays nothing is silent, and so is a
recording of a muted microphone. A recording of a muted speaker is
not silent, because the recording reads the sink's monitor ports,
which carry what the sink receives, and `spec.mute` silences the
sound only after those ports. So muting a speaker silences the room
and does not change the recording.

### When the API refuses a request

Every error response is an `application/problem+json` document with
`type`, `title`, `status`, `detail`, and `instance`. `detail` quotes
the source of the error, such as the stderr of `pw-record`. `curl`
wrote the document to the output file, so read that file:

    kubectl -n default exec listen -- cat /tmp/speaker.wav

| Status | What it means | What to do |
| --- | --- | --- |
| 401 | The request has no client certificate and no token, or the `TokenReview` rejected the token | Check that the `Secret` has the certificate and key from the kubeconfig you use, or mint a token for the audience `audio-api` |
| 403 | The `SubjectAccessReview` denied the request | Bind `audio-capture-viewer` to your subject, as step 1 shows. The `WWW-Authenticate` header names the scope you need |
| 404 | The cluster has no `Sink` or `Source` with that name | Check the name with `kubectl get sinks` or `kubectl get sources` |
| 409 | The endpoint has no `status.node` | The device is absent. Power it on or connect it, and the operator publishes it again |
| 503 | The capture pod on the node already runs as many recordings as `CAPTURE_TAPS` allows (4 in the shipped manifest), refused the connection, or is not ready. Or the capture pod's leaf does not name its node or comes from a certificate authority that the API does not trust. Or PipeWire rejected `pw-record` | The response has `Retry-After: 5`. Wait five seconds and try again |

## 5. Clean up

    kubectl -n default delete pod listen
    kubectl -n default delete secret audio-client
    rm client.crt client.key

The `ClusterRoleBinding` from step 1 stays in force until you delete
it. If you needed it only for this recording, delete it too:

    kubectl delete clusterrolebinding audio-listener

## Pods with a claim can bypass this grant

A claim mounts the PipeWire socket of its node into the pod, so any
pod with any audio claim on a node can already record that node's
microphones and sinks. That access needs no RBAC grant, and nothing
records it as an `Event`. A grant on a `Source` therefore controls
only access through `audio-api`.
