---
name: automate-the-equipment
description: "Declare what the operator does with the equipment at the start and end of each reservation and when a condition changes: unpark and park the dome and mount, open and close the dust cap, cool and warm the camera, power devices from a switch, park on bad weather, and run a container as a Job. Use when setting up a dome or a roll-off roof, protecting equipment from weather, cooling a camera, or testing procedures against the simulators."
---

This skill is the guide at https://liken.sh/observatory/docs/guides/automate-the-equipment/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Automate the equipment

In this guide you write the procedures of a typical site: the dome
opens only in safe weather, the mount unparks, the dust cap opens, and
the camera cools. At the end of the night, and when the weather turns
bad, the operator closes everything in the right order. You need the
resources from [Describe your equipment](https://liken.sh/observatory/docs/guides/describe-your-equipment/).

Each resource's spec tells the operator what to do with the equipment:

* `activation` runs when the reservation starts the telescope.
* `deactivation` runs when the reservation ends, while every device is
  still connected.
* `triggers` run when a condition changes during the reservation,
  such as the weather station reporting unsafe weather.

## Actions

Each field is a list of actions, and the actions run in order. An
action is a target state, not a command. The operator reads what the
device reports and sends nothing when the device is already in that
state, so an action is safe to run twice, and safe to run again after
the operator restarts.

| Kind | Action | Default timeout |
|---|---|---|
| `Dome`, `Mount` | `state: Parked` or `state: Unparked` | 10 min |
| `DustCap` | `state: Open` or `state: Closed` | 10 min |
| `FlatPanel` | `state: Lit` or `state: Dark` | 10 min |
| `Camera` | `cool: {celsius, within}`: set the cooler, and wait until the sensor is within `within` degrees, 0.5 by default | 20 min |
| `Camera` | `warm: {celsius, within}`: warm the sensor to within `within` degrees of that temperature, then switch the cooler off | 10 min |
| any kind, `Telescope`, `Observatory` | `job`: run a container once, as a Kubernetes `Job` | 10 min |
| any kind, `Telescope`, `Observatory` | `notify`: ask a person to do what no driver can, such as covering the telescope. It never waits for the person. | none |

The API server refuses an action that the kind does not support. Every
action also takes `timeout`, such as `timeout: 30m`, and an action
that passes its timeout fails.

## Start and end the night

```yaml
apiVersion: observatory.liken.sh/v1alpha1
kind: Mount
metadata:
  name: east
spec:
  telescope: east
  driver: {name: indi_eqmod_telescope}
  activation:
    - state: Unparked
  deactivation:
    - state: Parked
---
apiVersion: observatory.liken.sh/v1alpha1
kind: DustCap
metadata:
  name: east
spec:
  opticalTrain: east-imaging
  driver: {name: indi_snapcap}
  activation:
    - state: Open
  deactivation:
    - state: Closed
---
apiVersion: observatory.liken.sh/v1alpha1
kind: Camera
metadata:
  name: east-main
spec:
  opticalTrain: east-imaging
  driver: {name: indi_asi_ccd}
  activation:
    - cool: {celsius: -10, within: 0.5}
  deactivation:
    - warm: {celsius: 5}
```

The operator unparks the mount, but it never starts or stops tracking.
Whether a mount tracks after it unparks depends on its driver. You
align and start tracking from KStars.

Warm the camera before the cooler goes off. A sensor that loses its
cooling at -10 °C warms by tens of degrees in seconds, and that stress
can damage it. A cooler cannot warm a sensor above the air around it,
so on a cold night `warm` may not reach its target. In that case it
switches the cooler off at its timeout, notes the temperature it
reached, and does not fail.

If the camera's driver restarts during the night, the operator sends
it the temperature of the first `cool` action again.

## The order of the procedures

The tree sets the order of the procedures, so most setups need no
explicit order. Activation runs from the top of the tree down, in
these tiers:

1. the `Observatory`'s own procedures
2. the procedures of the observatory's devices, such as the dome
3. the `Telescope`'s own procedures
4. the procedures of the telescope's own devices, such as the mount
5. the procedures of the devices on its optical trains, such as the
   dust cap and the camera

Each tier starts when the tier before it ends, and the procedures of
one tier run at the same time. Deactivation runs the same tiers from
the bottom up. So the dome opens before the mount unparks, and the
mount parks before the dome closes, without anything more in the
spec.

When two telescopes share an observatory, the observatory's procedures
run once: activation when the first reservation starts, and
deactivation when the last one ends.

To order two resources in the same tier, add `after` to an action. It
lists resources, as `{kind, name}`, whose procedures for the same step
must finish first. `{kind: Mount}` with no name means every `Mount` in
the observatory.

## Wait for a condition

`requires` makes an action wait until conditions are met. This dome
opens only while the weather station reports `Safe`, and waits up to
the action's timeout for it:

```yaml
apiVersion: observatory.liken.sh/v1alpha1
kind: Dome
metadata:
  name: backyard
spec:
  observatory: backyard
  driver: {name: indi_rolloffino}
  activation:
    - state: Unparked
      requires:
        - {kind: WeatherStation, name: backyard, type: Safe}
  deactivation:
    - state: Parked
```

Each entry names a resource and one of its conditions, and `status`
is `"True"` unless you set it. The action's summary says what it waits
for, such as `Waiting for WeatherStation backyard Safe=True`.

`requires` applies only to the operator's own actions. When someone
moves the equipment from KStars, only the drivers' park locks can stop
the move.

An action's `requires` waits inside the `Activation` step, after
every device is powered on and connected. To keep the equipment off
until a condition is met, list the condition in the resource's own
`spec.requires` instead. [Set up a portable
telescope](https://liken.sh/observatory/docs/guides/set-up-a-portable-telescope/) does this with a
person's `SetUp` and the weather station's `Safe`.

When two telescopes share a dome, make each mount wait for the dome. The
second telescope can start its session while the dome is closed for the
rain. When the rain ends, its mount could unpark before the dome opens,
the dome's park lock would refuse that, and the activation would fail:

```yaml
kind: Mount
spec:
  activation:
    - state: Unparked
      requires:
        - {kind: Dome, name: backyard, type: Parked, status: "False"}
      timeout: 2h
```

The timeout includes the wait, so make it longer than the rain and the
safe weather that your dome waits for before it opens again.

For a dome, `Unparked` means open and `Parked` means closed. The
operator sets each dome's driver to close the shutter when the dome
parks and open it when the dome unparks, so one action moves both.

## React to the weather

A trigger runs its actions once each time its condition changes to the
status that the trigger names. This dome closes as soon as the weather
turns unsafe, and opens again after 20 minutes of safe weather:

```yaml
spec:
  triggers:
    - when: {kind: WeatherStation, name: backyard, type: Safe, status: "False"}
      run:
        - state: Parked
          after: [{kind: Mount}]
    - when: {kind: WeatherStation, name: backyard, type: Safe, for: 20m}
      run:
        - state: Unparked
```

Give each mount its own trigger on the same condition, to park:

```yaml
spec:
  triggers:
    - when: {kind: WeatherStation, name: backyard, type: Safe, status: "False"}
      run:
        - state: Parked
```

These details make it work:

* Triggers do not follow the order of the tree, so the dome's park
  sets `after: [{kind: Mount}]`. Without it, the dome tries to park
  while a mount is still unparked, and the park lock refuses it.
* `for: 20m` waits until the condition has had that status for 20
  minutes. A change before then cancels the run, so a station that
  switches between safe and unsafe does not open and close the roof
  every few minutes.
* A run that has started finishes, even if the condition changes in
  the meantime. A brief `Unknown` from a station that reconnects does
  not stop a park halfway.
* A trigger that only parks or closes also works while the reservation
  activates, while it ends, and after it failed. The operator tries it
  again until the device starts to move, and nothing unparks or opens
  while it holds. [Triggers that close the
  equipment](https://liken.sh/observatory/docs/concepts/procedures/#triggers-that-close-the-equipment)
  gives the rules.

The mount stays parked when the weather clears, because its trigger only
parks. You decide when to unpark it again.

**No trigger runs while the operator or the API server is down.** The
operator stops about 15 seconds after it loses the API server, so that
two copies of it never move your equipment. A roof that already closes
goes on, and so does a move that the operator sends in those seconds.
Rain that starts after that closes nothing until the API server is back.
The same is true while the API server answers but refuses the operator's
writes, also when it refuses only the writes of the status, such as after
a mistake in the operator's RBAC. A trigger acts only on a condition that
the API server has stored.

A roof that must close then needs protection of its own, outside the
cluster. INDI's dome driver has no weather rule that could take over:
only a controller of a roof with its own rain sensor closes without the
cluster. If your roof has such a controller, leave its rain rule on. The
operator doesn't change it.

### Close the roof when the station is silent

**By default, nothing closes the roof when the weather station stops
reporting.** `Safe` is then `Unknown`, not `False`, such as when the
station's pod stops or its driver disconnects. The triggers above don't run, so an open roof stays open, also in the rain. The operator
does not choose for you, because it can't know whether your roof has to
close.

If the equipment stands under a roof, add a trigger on `Unknown` to the
dome:

```yaml
spec:
  triggers:
    - when: {kind: WeatherStation, name: backyard, type: Safe, status: Unknown, for: 5m}
      run:
        - state: Parked
          after: [{kind: Mount}]
```

And to each mount:

```yaml
spec:
  triggers:
    - when: {kind: WeatherStation, name: backyard, type: Safe, status: Unknown, for: 5m}
      run:
        - state: Parked
```

`for: 5m` gives a station that restarts the time to come back. Choose a
time for which you'd leave the roof open without knowing the weather.
When the station reports `Safe` again, the dome opens after the 20
minutes of its other trigger.

To check it, delete the station's pod several times within five minutes,
and watch the dome:

```sh
kubectl get weatherstation,dome,mount -n observatory -w
```

**This trigger doesn't notice a station whose readings are old.** `Safe`
stays at the last value that the driver reported, for as long as the
driver is connected. So when the last value was `True`, the roof stays
open in the rain in two cases:

* The driver hangs. It then sends nothing more, and its pod still runs.
* The driver runs but can't read the station, such as when somebody
  unplugs the sensor. INDI's weather drivers then report `Alert` for the
  readings and leave the verdict on the weather as it was.

Look at the readings yourself when you leave the roof open. Their state
is `Alert` while the driver can't read the station:

```sh
kubectl get weatherstation backyard -n observatory -o jsonpath='{.status.parameters.state}{"\n"}'
```

A driver that hangs shows its last readings here, with the state that
they had. For equipment that must not get wet, use a rain sensor that
closes the roof by itself, without a computer.

A trigger can use the state conditions of the devices, such as
`Parked` on a `Mount` or `Safe` on a `WeatherStation`. [Reading the
status](https://liken.sh/observatory/docs/reference/reading-the-status/#state-conditions) lists
them all.

## Power devices from a switch

A device's `power` names the output of a `Switch` that powers it,
numbered from 1. The operator switches the output on before it starts
the device's pod, and off after the pod stops:

```yaml
apiVersion: observatory.liken.sh/v1alpha1
kind: Switch
metadata:
  name: east
spec:
  telescope: east
  driver: {name: indi_simulator_io}
---
apiVersion: observatory.liken.sh/v1alpha1
kind: Camera
metadata:
  name: east-main
spec:
  opticalTrain: east-imaging
  driver: {name: indi_asi_ccd}
  power: {switch: east, output: 1}
```

Several devices can use one output, such as the devices on a USB hub
that draws from one 12 V line. A resource that sets `spec.device`
takes no `power`, because the resource that runs the driver controls
the device's power.

The operator switches an output through INDI's output interface, the
property `DIGITAL_OUTPUT_<n>` of the switch's driver. The simulator
`indi_simulator_io` has it. Many power boxes have drivers with power
properties of their own and no `DIGITAL_OUTPUT_<n>`, and the operator
cannot switch those. Check the driver's properties in KStars before
you rely on `power`.

## Run a container

A `job` action runs a container once, for anything that the other
actions cannot do, such as switching a dew heater's relay or posting
to a webhook. The operator creates a Kubernetes `Job` in the
resource's namespace, and the action ends when the `Job` ends:

```yaml
spec:
  activation:
    - job:
        image: curlimages/curl:8.24.0
        command: [curl, -fsS, -d, "roof opening", https://ntfy.example/backyard]
```

The container runs as user 1000 with no capabilities and a read-only
root filesystem, with a writable `/tmp`. The operator adds these
variables to its environment:

| Variable | Value |
|---|---|
| `LIKEN_OBSERVATORY` | the resource's `Observatory`, such as `backyard` |
| `LIKEN_TELESCOPE` | the resource's `Telescope`, for a resource of a telescope |
| `LIKEN_RESOURCE` | the resource, such as `Dome/backyard` |
| `LIKEN_TRIGGER` | the procedure, such as `activation` or `triggers[0]` |
| `INDI_HOST`, `INDI_PORT` | the resource's INDI server |

So a script can read and write any INDI property through `INDI_HOST`
and `INDI_PORT`. When the container fails, the action fails, and its
summary gives the exit code and the last lines of the container's
output. Kubernetes deletes the `Job` an hour after it finishes, so
you can read its logs until then.

**Put the park first in a `deactivation`.** Its actions run in the order
that you give them, also in the rain. A `job` before the `state: Parked`
of a dome or a mount keeps the roof open until the `job` ends, and the
roof stays open when the `job` fails. So write the park first, and the
`job` after it:

```yaml
spec:
  deactivation:
    - state: Parked
    - job:
        image: curlimages/curl:8.24.0
        command: [curl, -fsS, -d, "roof closed", https://ntfy.example/backyard]
```

## Ask a person

A `notify` action asks a person to do what no driver can, such as
covering a portable telescope at the end of the night:

```yaml
spec:
  deactivation:
    - notify: Cover the telescope and carry it in
```

The action is `Done` at once, and the next action runs, so parking
the mount and warming the camera never wait for a person. The
resource's `AttentionNeeded` condition turns `True` with the request
as its message, and the change posts a `Warning` Event with the reason
`Notified`. `AttentionNeeded` turns `False` when the resource's next
activation starts, and when someone writes the resource's `SetUp`
after the request, as `kubectl liken observatory take-down` does.
[Set up a portable telescope](https://liken.sh/observatory/docs/guides/set-up-a-portable-telescope/)
uses both.

## Test the procedures with the simulators

Run your procedures against the example observatory from
[Install](https://liken.sh/observatory/docs/guides/install/) before you trust them with real
equipment. The INDI server images contain `indi_getprop` and
`indi_setprop`, so you can drive a simulator through `kubectl exec`.

Make the simulated weather unsafe with a strong wind. The simulator
publishes its weather parameters every 60 seconds, so the second
command asks for them now:

```sh
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_CONTROL.Wind;Gust=40;30"
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_REFRESH.REFRESH=On"
```

The mounts park, and then the dome parks. Calm the wind, and the dome
opens again after the trigger's 20 minutes:

```sh
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_CONTROL.Wind;Gust=0;0"
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_REFRESH.REFRESH=On"
```

Each resource's `status.procedures` has the last run of each
procedure, with every action and its result. Its Events show when
each run started and ended:

```sh
kubectl get dome lab -n observatory -o jsonpath='{.status.procedures}' | jq
kubectl events -n observatory --for dome/lab
```
