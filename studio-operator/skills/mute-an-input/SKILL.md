---
name: mute-an-input
description: "Mute an input of a Behringer X18 or XR18 from the cluster, or end its mute, with a kubectl patch of status.commands.mute on its Mixer, read the result, and give a program the right to mute and nothing else. Use when a microphone should be muted from a script, a key, or a screen, when a mute has the result Failed with Expired, Unreachable, NotConfirmed, or UnknownInput, or when the API server refuses a patch of mixers/status."
---

This skill is the guide at https://liken.sh/studio/docs/guides/mute-an-input/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Mute an input

People hear their microphones and instruments through the mixer, so only
the mixer can silence one for them. You can ask the operator to mute an
input, or to end its mute. It is the only setting of a mixer that the
operator changes.

A mute is a command, and not a part of the `spec`. The operator sends it
once. If somebody then presses the button on the mixer, the operator
leaves it as they set it.

You need a `Mixer` that is `Reachable`, as in [Connect a
mixer](https://liken.sh/studio/docs/guides/connect-a-mixer/), and the right to
[patch its status](#let-a-program-mute-inputs).

## Send a mute

This mutes input 9 of the mixer `rack`:

```sh
id=$(uuidgen)
at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
kubectl patch mixer rack --subresource=status --type=merge -p '
  {"status": {"commands": {"mute": {"9":
    {"id": "'$id'", "at": "'$at'", "muted": true}}}}}'
```

- The key, `"9"`, is the number of an input in `status.inputs`. Use
  `aux` for the stereo aux input. Each input has a command of its own, so
  one patch can mute several inputs, and it leaves the others alone.
- `id` is a value that no other command has. The operator ignores a
  second command with the `id` of the last one.
- `at` is the time now. The operator sends nothing that is more than five
  seconds old, because a late mute would surprise people. So run the three
  lines together, and keep the clock of your computer right.
- `muted` is the state that you want. Use `false` to end the mute.

## Read the result

```sh
kubectl get mixer rack -o jsonpath='{.status.results.mute.9}{"\n"}'
```

```json
{"id":"7f0c2f0e-6d0c-4d1e-9a57-0b1c3a0a52f4","result":"Confirmed"}
```

Compare the `id` with yours. `Confirmed` means that the mixer reported the
state that you asked for, also when the input was in that state before.
`status.inputs` has the state of each input now, and follows the
buttons on the mixer too.

`Failed` has a reason. The operator never tries again on its own, so send
a new command if you still want the mute.

| Reason | What to do |
| --- | --- |
| `Expired` | `at` was more than five seconds from the operator's time, in the past or in the future. Check the clock of the computer that sent it. |
| `Unreachable` | The operator had no connection to the mixer, or the mixer didn't answer within two seconds. Look at [the condition `Reachable`](https://liken.sh/studio/docs/guides/connect-a-mixer/#when-the-mixer-isnt-reachable-or-ready). If the connection broke after the command left, the mixer can still have muted the input. |
| `NotConfirmed` | The mixer answered within two seconds, and the input was in the other state. The network lost the command, or somebody pressed the button at the same moment. |
| `UnknownInput` | The mixer has no input with this number, or the operator doesn't know the model of the mixer. |

A command can also have no result. A newer command for the same input
replaces it, and the operator ignores the commands that it finds when it
starts. If nothing has the `id` of your command after a few seconds, look
at `status.inputs`, and send a new one.

The operator writes no log line and no `Event` about a command, and its
other messages don't say which input somebody muted. A program can send a
mute for each key of a keyboard, and somebody may type a password on it.

## Let a program mute inputs

Give the program the verb `patch` on `mixers/status`, and not `update`:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: mute-the-rack
rules:
  - apiGroups: [studio.liken.sh]
    resources: [mixers, mixers/status]
    resourceNames: [rack]
    verbs: [get]
  - apiGroups: [studio.liken.sh]
    resources: [mixers/status]
    resourceNames: [rack]
    verbs: [patch]
```

RBAC can only allow a whole status, and the rest of this one decides what
a session records. So the base has a `ValidatingAdmissionPolicy` named
`studio-mixer-commands`. It refuses a change of any field but
`status.commands` from a client that has `patch` on `mixers/status` and
doesn't have `update`. A cluster administrator has both verbs, so the
policy doesn't limit you.
