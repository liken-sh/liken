---
name: install
description: "Install recording-operator and the Recording, Recorder, and Song resource definitions from its kustomize base, create the outbox on a filesystem that the kubelet does not use and the archive with permissions for uid 1000, allow the operator and the screen to reach the recorders and the splitter and the player of a song, and the tuner to reach audio-api, through a NetworkPolicy, pin the images by version or digest, and upgrade or remove the operator. Use when a cluster needs Recording, Recorder, or Song objects, when kubectl reports no resource type recordings, recorders, or songs, or when Capturing is Unknown with RecorderUnreachable on every session."
---

This skill is the guide at https://liken.sh/recording/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

You install the operator once for the cluster, and then create two
volume claims in the namespace of your studio. You need:

- `kubectl` with cluster-admin rights.
- [`audio-operator`](https://liken.sh/audio/docs/guides/install/), which
  publishes your audio interface as a `Source`. It must let a client
  that isn't root connect to PipeWire, because the recorder runs as user
  1000. If your version doesn't, the reason of `Capturing` stays
  `Connecting`, and you need to upgrade `audio-operator`.
- [`studio-operator`](https://liken.sh/studio/docs/guides/install/), and
  a [`Studio`](https://liken.sh/studio/docs/guides/describe-the-wiring/)
  that is ready.
- One CPU and 128 MiB of memory on the machine of the audio interface that
  no other pod requests. The recorder requests that much during a session.
  It uses little of the CPU, but on a busy machine the kernel shares the CPU
  by the requests, and a recorder that waits too long for its turn loses
  audio.
- For a machine that is busy during a session, a `DeviceClass` that
  [allows realtime priority](https://liken.sh/audio/docs/guides/install/#allow-realtime-priority).
  The recorder's audio thread then runs before every program at normal
  priority. The recorder claims the audio interface through the class that
  the `Studio` or its `Mixer` names in `class`, so name that class there.

To save the notes of a keyboard or a synthesizer beside the audio, you also
need [`midi-operator`](https://liken.sh/midi/docs/guides/install/). Without it,
sessions record the audio alone.

## 1. Apply the base

Add the base to your own kustomization, and pin the manifests and the
image to one release. The
[GitHub releases](https://github.com/liken-sh/liken/releases) list each
tag and the version of every component in it, and a component's version
is the tag that last released it:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - https://github.com/liken-sh/liken//recording-operator/deploy?ref=<version>
images:
  - name: ghcr.io/liken-sh/recording-operator
    newTag: <version>
```

The recorder, the listener, the screen, the splitter, the player, and the conductor run at the
same version as the operator, so this entry pins all of their images. Don't leave it out. The base names the tag `:latest`, and a
machine that already has a `:latest` of the recorder's image keeps using
that one. After an upgrade, an old recorder could then get a session file
that it doesn't understand.

Apply it with `kubectl apply -k` and the directory of your
kustomization. The base puts these in the cluster:

- the `Recording`, `Recorder`, and `Song` resource definitions, which are all
  namespaced;
- the `PriorityClass` `recorder-player`, for the pod that plays the
  [layers of a song](https://liken.sh/recording/docs/guides/record-a-song-in-layers/). Its priority is -10,
  below the 0 of a pod without a class, so on a full machine a session takes the
  place of that pod. That pod never takes the place of another one;
- the `PriorityClass` `recorder-tuner`, which is the same for the pod of the
  [tuner](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch) and of the
  [chord finder](https://liken.sh/recording/docs/guides/show-the-chords/), and for the `Job` that finds
  the [chords of a session](https://liken.sh/recording/docs/guides/record-a-session/#the-chords-of-a-session);
- the `PriorityClass` `recorder-conductor`, which is the same for the pod that sends a
  [MIDI clock](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/), and for the one that saves the notes
  of the sequencers;
- the `recording-operator` `Deployment`, with one replica, and its
  `ServiceAccount` in `liken-system`;
- a `ClusterRole` that lets the operator read every `Recording`,
  `Studio`, `Source`, `Synthesizer`, and `MidiClock`, write the status, the annotations, and the
  finalizer of a `Recording`, post `Event`s, create, read, and delete
  `Pod`s, `Job`s, and `ResourceClaim`s, create and delete `ConfigMap`s,
  and read a `PersistentVolumeClaim`, in every namespace.
  For the layers of a song, it also reads every `Song` and writes its status.
  For the screen of a `Recorder`, it also lets the operator write the
  status of a `Recorder`, and create, read, replace, and delete
  `Deployment`s, `ServiceAccount`s, and `RoleBinding`s. For the keys that take
  a part out of a song, it allows creating, reading, and deleting `Role`s, and
  `patch` on `Recorder`s, which the operator gives to a screen and never uses
  itself. For a `Recorder` with [`spec.clock`](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/), it
  creates a `Role` in its namespace that lets the pod of the clock read that one
  `Recorder`. For the tuner and the chord finder, it
  allows `get` on `sources/audio`, the sound of every `Source`, because
  Kubernetes lets the operator give them only what it has itself. The
  operator never listens. It can also create pods that claim any audio
  interface, so its token gives access to the sound in any case. For the mutes, it
  allows reading every `Mixer` and `patch` on its status for the same reason. A
  policy of `studio-operator` lets that `patch` change
  [only the commands](https://liken.sh/studio/docs/guides/mute-an-input/#let-a-program-mute-inputs).
  For the keys of [a click and drums](https://liken.sh/recording/docs/guides/play-with-drums/), it allows
  replacing `Role`s, and reading and changing `Sequencer`s, which the operator gives to
  a screen too and never changes itself;
- the `ClusterRole` `recorder-control`, which the operator binds to the
  `ServiceAccount` of a screen, in the namespace of its `Recorder`. It
  allows a screen to read the
  `Recorder`s, `Studio`s, and `Recording`s there, and to create and change
  `Recording`s. Whoever takes over a screen's token can therefore also
  destroy audio that isn't archived yet. For a `Recorder` with
  [`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), the operator creates one more
  `Role` in its namespace, which allows the screen to change that one
  `Recorder`. For one with [`spec.clock`](https://liken.sh/recording/docs/guides/play-with-drums/), another `Role`
  allows the same, reading the `Sequencer`s of the namespace, and changing the ones that
  follow its clock;
- the `ClusterRole` `recorder-live` and a `ClusterRoleBinding` of the same
  name. It allows reading every `Mixer`, `Synthesizer`, and `MidiClock` of the cluster. The
  operator adds the `ServiceAccount` of each screen whose `Recorder` has
  `spec.live`, and nobody else;
- the `ClusterRole` `recorder-tuner` and a `ClusterRoleBinding` of the same
  name, which are both empty. When a `Recorder` has
  [`spec.tuner`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch),
  the operator adds the `ServiceAccount` of its tuner, and `get` on
  `sources/audio` for the `Source`s of its `Studio`. For a `Recorder` with
  [`spec.chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/), it adds the one of the chord finder, and
  the `Source` of those inputs. Don't add `rules` or
  `subjects` to these two in your kustomization, or each apply takes the
  access away;
- the `ClusterRole` `recorder-layers`. When a `Recorder` has
  [`spec.layers`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), the operator binds it to
  the `ServiceAccount` of its screen, in the namespace of the `Recorder`. It allows
  reading, creating, and changing the `Song`s there, and writing their status, which has the
  chords of the takes;
- the `ClusterRole` `recorder-mute` and a `ClusterRoleBinding` of the same name,
  which are both empty like `recorder-tuner`. When a `Recorder` has `spec.layers`
  or `spec.playAlong`, the operator adds its screen, and the access to mute the inputs of the `Mixer`s
  of its `Studio`. All of these screens share the role, so each one can mute the
  `Mixer`s of the others. Don't add `rules` or `subjects` to these two either;
- a `Role` in `liken-system` that lets the operator create, read, and
  renew the `Lease` named `recording-operator`.

Check that it runs:

```sh
kubectl -n liken-system rollout status deployment/recording-operator
kubectl get recordings -A
```

The second command prints `No resources found` until you create one.

## 2. Create the outbox and the archive

A session writes to one claim and ends up in the other:

- **The outbox** has the audio while you play. Put it on a disk of the
  machine that has the audio interface, so that recording doesn't
  depend on your network. It needs a filesystem that the kubelet doesn't
  use.
- **The archive** has the finished files. It can be a share of a file
  server.

Many `Recording`s can use the same two claims.

### Give the outbox its own filesystem

**Don't put the outbox on the filesystem where the kubelet keeps its
pods or the container runtime keeps its images.** The kubelet watches the
free space of both. When too little is left, by default 10% of the
kubelet's and 15% of the images', it
[evicts pods](https://kubernetes.io/docs/concepts/scheduling-eviction/node-pressure-eviction/)
and accepts no new ones. So a long session on that filesystem ends with
the recorder evicted. The archive's `Job` can't start on the machine
either, although it would free the space.

On a disk of its own, a full outbox stops only the recording. The
recorder keeps what it has, and the archive's `Job` still runs.

The class `local-path` of k3s keeps its volumes on the machine's system
disk unless you change its path, and that is usually the kubelet's
filesystem. Use a separate disk or partition instead. This example is for
one that is mounted at `/mnt/recording-outbox` on the machine `studio-1`.

While the disk is mounted, create a directory on it for the outbox, and
point the volume at that directory:

```sh
sudo mkdir /mnt/recording-outbox/sessions
```

**Don't point the volume at the place where the disk is mounted.** That
directory exists on the system disk too. If the machine starts again
without the outbox's disk, for example after a power loss during a
session, the recorder would write to the system disk and start the
session over. The directory `sessions` exists only on the outbox's disk.
Without the disk, the kubelet can't mount the volume, so the recorder
waits and `Capturing` says so. It goes on with the same files when the
disk is back.

```yaml
apiVersion: v1
kind: PersistentVolume
metadata:
  name: recording-outbox
spec:
  storageClassName: recording-outbox
  capacity: { storage: 100Gi }
  accessModes: [ReadWriteOnce]
  persistentVolumeReclaimPolicy: Retain
  local: { path: /mnt/recording-outbox/sessions }
  nodeAffinity:
    required:
      nodeSelectorTerms:
        - matchExpressions:
            - { key: kubernetes.io/hostname, operator: In, values: [studio-1] }
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: recording-outbox
  namespace: music
spec:
  storageClassName: recording-outbox
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 100Gi
```

To check it, run a pod that mounts the claim beside an `emptyDir`, which
is always on the kubelet's filesystem. The `nodeSelector` matters if you
use another storage class, because some classes create the volume on the
machine of the first pod that mounts it:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: outbox-check
  namespace: music
spec:
  restartPolicy: Never
  nodeSelector: { kubernetes.io/hostname: studio-1 }
  containers:
    - name: df
      image: busybox
      command: [df, -h, /outbox, /kubelet, /]
      volumeMounts:
        - { name: outbox, mountPath: /outbox }
        - { name: kubelet, mountPath: /kubelet }
  volumes:
    - name: outbox
      persistentVolumeClaim: { claimName: recording-outbox }
    - name: kubelet
      emptyDir: {}
```

```sh
kubectl -n music logs outbox-check
kubectl -n music delete pod outbox-check
```

The lines are the outbox, the kubelet's filesystem, and the images'. If
the outbox has the same size and the same free space as one of the
others, it shares that filesystem.

### Create the archive

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: recordings
  namespace: music
spec:
  storageClassName: <the class of your file server>
  accessModes: [ReadWriteMany]
  resources:
    requests:
      storage: 1Ti
```

Each track takes about 520 MB an hour at 48 kHz, so 18 tracks take
about 9.3 GB an hour. The outbox needs room for every session that isn't
archived yet. When it has room for less than an hour of the running
session, the message of `Capturing` says so, and the operator posts an
`Event` with the reason `OutboxLow`.

**The archive must accept writes from user 1000 and group 1000.** The
recorder and the archive's `Job` run as that user. Kubernetes doesn't
change the owner of the files on an NFS share, so set the owner or the
permissions on the file server.

**If you delete the outbox claim, you lose the audio that isn't archived
yet.** Before you delete it, or its namespace, check that `Archived` is
`True` for every `Recording`:

```sh
kubectl get recordings -A
```

One claim can be both the outbox and the archive, if you have only one
disk. The archive then doesn't protect you from the loss of that disk.

## 3. Let the operator reach the recorders

The operator reads each recorder's state from its pod, on TCP port 8080.
If a `NetworkPolicy` in the namespace of your studio denies incoming
traffic, allow that connection:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recording-operator-reads-recorders
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: recorder
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: recording-operator
      ports:
        - { protocol: TCP, port: 8080 }
```

A [screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/) reads the state
and the levels from the same port. Its pod is in the namespace of the
`Studio`, so it needs a rule of its own:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-screen-reads-recorders
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: recorder
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/managed-by: recording-operator
              app.kubernetes.io/component: screen
      ports:
        - { protocol: TCP, port: 8080 }
```

If the `Recorder` has
[`spec.live.notes`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays)
or [`spec.pads`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key),
add a third policy that is like the second one, but with
`app.kubernetes.io/component: listener` in its `podSelector`. With `spec.live.notes` and
[`spec.clock`](https://liken.sh/recording/docs/guides/play-with-drums/), add one with
`app.kubernetes.io/component: sequencer-listener` too. If it has
[`spec.tuner`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch), add one
with `app.kubernetes.io/component: tuner`, and if it has
[`spec.chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/), one with
`app.kubernetes.io/component: chords`. The operator itself connects to none
of them, with one exception. If you give the chord finder
[another model](https://liken.sh/recording/docs/guides/show-the-chords/#give-the-chord-finder-another-model), the operator reads its name
from the chord finder. Copy the rule for the operator from the first policy into the one of the
chord finder.

A policy that denies outgoing traffic from `liken-system` needs a rule
for the same port. One that denies outgoing traffic from the namespace of
your studio needs a rule for the screen's pod, to that port and to the API
server. Without the connection, a session still records, but
`Capturing` is `Unknown` and the operator can't tell you about gaps
until the session is archived. The screen shows Unknown during the
session.

### Let the operator and the screen reach the splitter

This matters only for a `Recorder` with
[`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/). The operator and the screen both
connect to the splitter on TCP port 8080. The operator reads its state, and the
screen also tells it which parts to leave out. If a policy denies incoming
traffic in the namespace of your studio, allow both:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-splitter
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: splitter
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: recording-operator
        - podSelector:
            matchLabels:
              app.kubernetes.io/managed-by: recording-operator
              app.kubernetes.io/component: screen
      ports:
        - { protocol: TCP, port: 8080 }
```

The splitter has no password. Anyone who can reach its port can see whether a
song plays, and choose which parts are out. It connects to nothing itself, so it
needs no rule for outgoing traffic.

### Let the screen reach the clock

This matters only for a `Recorder` with [`spec.clock`](https://liken.sh/recording/docs/guides/play-with-drums/).
The screen reads the bar from the pod that sends the beat. Its pod has the labels of the
other ones, with `app.kubernetes.io/component: conductor`:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-screen-reads-clock
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: conductor
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/managed-by: recording-operator
              app.kubernetes.io/component: screen
      ports:
        - { protocol: TCP, port: 8080 }
```

Without it, everything works, and the screen says `playing` in place of the bar.

### Let the operator and the screen reach the player

This matters only for a `Recorder` with
[`spec.layers`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/). The operator reads the state
of the player on TCP port 8080. The screen tells it what to play, and reads the
state and the waves of the layers. If a policy denies incoming traffic in the
namespace of your studio, allow both:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-player
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: player
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: recording-operator
        - podSelector:
            matchLabels:
              app.kubernetes.io/managed-by: recording-operator
              app.kubernetes.io/component: screen
      ports:
        - { protocol: TCP, port: 8080 }
```

The player has no password. Anyone who can reach its port can play any session of
the outbox and the archive into the room, and see the waves, but can't download the
sound or change a file. The player connects to nothing itself, so it needs no rule
for outgoing traffic.

### Let the operator reach the conductor

This matters only for a `Recorder` with
[`spec.clock`](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/). The operator reads what the clock
does from the conductor, on TCP port 8080. The screen connects to
it too, and has [a policy of its own](#let-the-screen-reach-the-clock). If a policy
denies incoming traffic in the namespace of your studio, allow the operator's requests:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-conductor
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: conductor
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: recording-operator
      ports:
        - { protocol: TCP, port: 8080 }
```

Without this connection the clock still starts and stops, but `status.clock` is absent
and `ClockReady` is `False`. The conductor itself connects only to the API server, where
it reads its `Recorder`. A policy that denies outgoing traffic from the namespace of your
studio needs a rule for that, or the clock never starts. The clock itself doesn't use the
network.

The port has no password. Anyone who can reach it can see whether the clock runs, its
tempo, and its bar, and can change nothing.

### Let the tuner reach audio-api

This matters only for a `Recorder` with
[`spec.tuner`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch).
The tuner's pod connects to `https://audio-api.liken-system.svc`. That
`Service` has port 443, and the pod behind it listens on 8443, which is the
port that a `NetworkPolicy` sees. The tuner's pod also needs DNS to find the
name. If a policy denies outgoing traffic from the namespace of your studio,
allow both:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-tuner-reads-audio-api
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: tuner
  policyTypes: [Egress]
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: audio-api
      ports:
        - { protocol: TCP, port: 8443 }
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
          podSelector:
            matchLabels:
              k8s-app: kube-dns
      ports:
        - { protocol: UDP, port: 53 }
        - { protocol: TCP, port: 53 }
```

The tuner needs no other connection. The screen reads the pitches from it on TCP
port 8080, so a policy that denies incoming traffic in the namespace of your studio
needs [a rule for that](#let-the-operator-and-the-screen-reach-the-recorder), and one
that denies outgoing traffic needs a rule for the screen's pod. If a policy denies
incoming traffic in `liken-system`, allow the tuner's pod to reach `audio-api` there
on the same port.

Before the tuner had a pod of its own, the screen's pod connected to `audio-api`. If
you have a policy with `app.kubernetes.io/component: screen` for that, change it to
the one above when you update the operator.

### Let the chord finder reach audio-api and the splitter

This matters only for a `Recorder` with [`spec.chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/).
The chord finder gets the sound of its inputs from `audio-api`,
as [the tuner](#let-the-tuner-reach-audio-api) does. With
[`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), it asks the splitter on TCP port
8080 how much later people hear the song. If a policy denies outgoing traffic from the
namespace of your studio, allow these and nothing else:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: recorder-chords
  namespace: music
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/managed-by: recording-operator
      app.kubernetes.io/component: chords
  policyTypes: [Egress]
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: liken-system
          podSelector:
            matchLabels:
              app: audio-api
      ports:
        - { protocol: TCP, port: 8443 }
    - to:
        - podSelector:
            matchLabels:
              app.kubernetes.io/managed-by: recording-operator
              app.kubernetes.io/component: splitter
      ports:
        - { protocol: TCP, port: 8080 }
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
          podSelector:
            matchLabels:
              k8s-app: kube-dns
      ports:
        - { protocol: UDP, port: 53 }
        - { protocol: TCP, port: 53 }
```

The screen reads the chords on TCP port 8080 of the chord finder, and tells it the address of
the splitter with that request. The finder accepts only an IP address with the port 8080 there.
If a policy denies incoming traffic in the namespace of your studio, the chord finder needs
[a rule for the screen](#let-the-operator-and-the-screen-reach-the-recorder) and, with
`chords.model`, one for the operator. Also,
[the policy of the splitter](#let-the-operator-and-the-screen-reach-the-splitter) needs the pods
with `app.kubernetes.io/component: chords` beside the ones of the screen.

### Who can read the state

The recorder's state has no password. Anyone who can reach the port can
read it: whether the session records, its length and its gaps, the free
space of the outbox, the level of each track, and the notes of the
instruments. Nobody can hear the audio or change the
session through it. The same goes for the tuner, whose state has the pitch of each
input that somebody plays, also between sessions, and never its sound. The state of the
chord finder has the chords of its inputs.

With `spec.chords.inputs` and `spec.layers`, the pod of the chord finder has the outbox too,
mounted read-only, because it finds the chords of each take in its files. So this one program can
read the sound of the sessions that aren't in the archive yet. Anyone who can reach its port and
knows the UID of a session can ask it for the chords in a stretch of these files. It answers with
names of chords and their places, and never with sound. It has no access to the archive.

If the access mode of the outbox is `ReadWriteOnce`, this pod runs on the machine with the audio
interface, because no other one can have the outbox at the same time. With `ReadWriteMany`, it can
run on any machine.

Continue with [Record a session](https://liken.sh/recording/docs/guides/record-a-session/).

## Choose the images yourself

The operator runs the images of the recorder, the screen, the splitter, and
`control` from its own registry, at its own tag. So if you change the
operator's tag, theirs change too. For example,
`ghcr.io/liken-sh/recording-operator:<tag>` runs
`ghcr.io/liken-sh/recording-operator-recorder:<tag>`,
`ghcr.io/liken-sh/recording-operator-screen:<tag>`,
`ghcr.io/liken-sh/recording-operator-splitter:<tag>`, and
`ghcr.io/liken-sh/recording-operator-control:<tag>`. The player of a song's
layers uses the recorder's image, and the tuner and the chord finder the
operator's. The conductor's pod uses the recorder's image and the one of
`control`. The model that splits a song is in an image of its own, which
`spec.playAlong.model.image` of a `Recorder` names.

If you set the operator's image by digest, it has no tag to copy. Set
the variable `RECORDER_IMAGE` too, or the operator exits with an error
that names the variable. Change it with each version of the operator: an older
recorder [can refuse a session](#go-back-to-an-older-version). Set `SCREEN_IMAGE` if you use a screen. Without
it, sessions still work, and `ScreenReady` is `False` with the reason
`ScreenImageUnknown`. If a `Recorder` has `playAlong`, set `SPLITTER_IMAGE` in
the same way, or `PlayAlongReady` is `False` with the reason
`SplitterImageUnknown`. If a `Recorder` has `clock`, set `CONTROL_IMAGE`, or
`ClockReady` is `False` with the reason `ControlImageUnknown`:

```yaml
images:
  - name: ghcr.io/liken-sh/recording-operator
    digest: sha256:<digest>
patches:
  - target:
      kind: Deployment
      name: recording-operator
    patch: |-
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value:
          name: RECORDER_IMAGE
          value: ghcr.io/liken-sh/recording-operator-recorder@sha256:<digest>
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value:
          name: SCREEN_IMAGE
          value: ghcr.io/liken-sh/recording-operator-screen@sha256:<digest>
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value:
          name: SPLITTER_IMAGE
          value: ghcr.io/liken-sh/recording-operator-splitter@sha256:<digest>
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value:
          name: CONTROL_IMAGE
          value: ghcr.io/liken-sh/recording-operator-control@sha256:<digest>
```

Every push to `main` that changes the operator publishes a development
build of all five images. It has no git tag, so pin the manifests to the full
sha of the commit, and the image to the build's version. The summary of
the CI run for that commit shows the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//recording-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/recording-operator
    newTag: 2026.09.03-007-dev-003-abcdef01
```

## Upgrade

An upgrade of the operator doesn't interrupt a session. A recorder's pod
keeps its image and its CPU request until the session ends, and the
archive's `Job` runs the new image. A screen restarts with its new image at
once. The space bar doesn't work and the monitor shows nothing during that
restart, so upgrade between sessions.

Releases up to `2026.12.22-002` requested a tenth of a CPU for the recorder.
Before you upgrade from one of them, check that the machine of the audio
interface has one CPU to spare. Otherwise the next session waits with the
reason `Unschedulable`.

From `2026.12.31-004` or older, a `Recorder` with a chord finder needs an edit:

- **List the inputs in [`chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/).** The chord finder and
  the key `L` need it now, and `playAlong` alone no longer starts a chord finder. Add the
  backing track for the chords of a song, and an instrument for what you play on its keys.
- **Remove `chords.off`.** The field is gone, and a strict apply refuses a manifest that has it.
  To turn the chords off, leave `chords.inputs` out.

A `tuner` without `inputs` now hears every channel that the `Recorder` records.

With `chords.inputs`, each session that a key starts has one more `Job` after the archive's, which
[saves the names of the chords](https://liken.sh/recording/docs/guides/record-a-session/#the-chords-of-a-session).

You can run more than one replica. Only the copy that holds the `Lease`
acts, and the others wait to take it over.

## Go back to an older version

First end every session and wait until its files are in the archive. An older
operator removes the fields of a status that it doesn't know, and then nothing
archives what they were about:

```sh
kubectl -n music get recordings
kubectl -n music wait recording/tuesday-practice --timeout=1h --for=condition=Archived
```

For a session with [the song](https://liken.sh/recording/docs/guides/record-a-session/#save-the-song-that-you-play-along-to)
or with a clock, also wait for `PlayAlongCaptured` or `PodsCaptured` in the same way. For one with `spec.chords`, wait for
`ChordsSaved`, because an older version doesn't save the chords any more.

If you went back while a session was still running:

- **A version before `2026.12.30-001` doesn't know the notes of the sequencers and the
  tempo.** It archives the tracks and leaves the pod that saves the notes running. Delete
  that pod: `kubectl -n music delete pod tuesday-practice-pods`. A newer version deletes it
  when it runs again, and `PodsCaptured` then has the reason `StatusLost`. The notes stay in
  the outbox, and `status.tempo` is lost.
- **A recorder before `2026.12.27-001` can't read a session that was saved with a clock or a
  song.** It refuses the session, or drops what the session knows about the clock of the
  files. Run the newer version again to archive it.

A version of `2026.12.30-007` or before doesn't know the
[listener of the sequencers](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays)
either. It leaves that pod running, and the pod keeps a virtual cable for each `Sequencer`.
When the older version runs, delete the `Deployment` and its `ResourceClaim`:

```sh
kubectl -n music delete deployments,resourceclaims -l app.kubernetes.io/component=sequencer-listener
```

A song keeps its bars on the sound after a moment that the session lost with the `breaks` of
its takes. A `control` of `2026.12.30-006` or before doesn't know them, and removes them when
somebody deletes or records a take. Copy such a song before you go back:
`kubectl -n music get songs -o yaml > songs.yaml`.

The recorder's image has to go with the operator, also if you set `RECORDER_IMAGE` yourself.
A recorder before `2026.12.27-001` refuses a session with a clock, with a song to play along
to, or for a song in layers, and records nothing. One before `2026.12.30-001` can't write the
tempo to `session.yaml`. The operator then archives the session without it, and the message
of `Archived` says so. `status.tempo` still has it.

## Remove the operator

Delete every `Recorder` first, so that nobody starts a session meanwhile,
and then every `Recording`, while the operator still runs. It archives the
ones that aren't archived yet, and the command returns when all of them
are gone:

```sh
kubectl delete recorders --all --all-namespaces
kubectl delete recordings --all --all-namespaces
```

Then delete the base, which removes the operator and the definitions. If
you delete the base first, nothing is left to archive a session or to
remove a `Recording`'s finalizer, and the definition of `Recording` stays in the
cluster until you do that yourself.

**This also deletes every `Song`,** and with it which take of which layer plays.
The sound stays in the archive, and `session.yaml` has the takes as they were at the
end of each session. To look up the later changes too, save the songs first:

```sh
kubectl get songs --all-namespaces -o yaml > songs.yaml
```

The archived files and both volume claims stay. The operator creates its
`Lease` itself, so delete it with
`kubectl -n liken-system delete lease recording-operator`.
