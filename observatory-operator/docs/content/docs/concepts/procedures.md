---
aliases: [/docs/reference/procedures/]
title: Procedures
weight: 40
---

# Procedures

A procedure is a list of actions that the operator runs on your
equipment when a reservation starts or ends, such as unparking the
dome, cooling the camera, and opening the dust cap at the start, and
the reverse at the end. A trigger is a list of actions that runs each time a condition
changes to a given status while its resource is active, such as
parking everything when the weather turns unsafe.
[Automate the equipment](/docs/guides/automate-the-equipment/) shows
how to write them.

Every device kind, the `Telescope`, and the `Observatory` have these
fields in their spec:

- `activation` runs as the resource's `Telescope` or `Observatory`
  turns `Active`, in the reservation's `Activation` step.
- `deactivation` runs as it stops being `Active`, in the
  `Deactivation` step, while every device is still connected.
- `triggers` lists triggers. Each trigger has a condition in `when`
  and the actions to run in `run`, as [Triggers](#triggers)
  describes.

The same kinds also have `requires`, which runs no action. It lists
the conditions that must be true before a session starts the
resource, such as a person's `SetUp`. [Requirements and
dawn](/docs/concepts/how-a-reservation-runs/#requirements-and-dawn)
describes how `requires` keeps a reservation waiting.

`activation`, `deactivation`, and each trigger's `run` are lists of
actions that run in order. An action describes a target state, so
running it twice is safe. The operator reads what the device reports,
and sends nothing when the device is already in that state. Each kind
accepts only its own actions, and the CRD rejects the others:

| Kind | Action | Default timeout |
|---|---|---|
| `Dome`, `Mount` | `state: Parked` or `state: Unparked` | 10 min |
| `DustCap` | `state: Open` or `state: Closed` | 10 min |
| `FlatPanel` | `state: Lit` or `state: Dark`, the light | 10 min |
| `Camera` | `cool: {celsius, within}`: write the setpoint and wait until the sensor is within `within`, 0.5 °C by default | 20 min |
| `Camera` | `warm: {celsius, within}`: warm the sensor, then switch the cooler off | 10 min |
| every kind, `Telescope`, `Observatory` | `job: {image, command, args, env}`: run a container once as a Kubernetes `Job` | 10 min |
| every kind, `Telescope`, `Observatory` | `notify: <text>`: ask a person to do something, and continue at once | none |

A `notify` is for what no driver can do, such as covering a portable
telescope. The action is `Done` at once, with the summary
`Notified: <text>`, and never waits for the person. The operator then
sets the resource's
`AttentionNeeded` condition to `True`, with the reason `Notified` and
each open request as its message. The transition posts a `Warning`
Event. `AttentionNeeded` becomes `False` in two cases:

- With the reason `Activated`, when the resource's next activation
  begins.
- With the reason `Acknowledged`, when a person writes the resource's
  `SetUp` condition after the request, as
  `kubectl liken observatory take-down` does. The condition's message
  is then the message of that `SetUp`, such as `Taken down by ada`.

When the operator expires `SetUp` at dawn, `AttentionNeeded` does not
change. A resource that never ran a `notify` has no `AttentionNeeded`.

A cooler cannot warm a sensor above the air around it, so on a cold
night a `warm` can reach its timeout before the sensor reaches the
setpoint. The action then still switches the cooler off and does not
fail, and its summary gives the sensor's temperature at the timeout,
such as `warmed Camera east-main to 2.5 °C by the timeout`. On a camera
with no cooler, `warm` has nothing to do and is `Done`.

Some drivers define no `CCD_COOLER`, so the operator can't switch the
cooler off. On such a camera, a `warm` that doesn't reach the setpoint is
still `Done` when the session's `cool` found no `CCD_COOLER` either, and
the summary of that `cool` says `which has no CCD_COOLER`. It is `Done`
too when the session never cooled the camera. If the session cooled it
and no `cool` says so, or if the driver had `CCD_COOLER` earlier during
the `warm`, the cooler can still be on over a cold sensor. The `warm` then
fails, and `SafeToPowerOff` stays `False`.

If the session cooled the camera and its driver no longer reports a
temperature, the sensor can still be cold. `warm` then waits for a
temperature until its timeout, and fails if none comes. When a `cool` of
`spec.triggers` ran several times, the operator knows only its last run,
so it treats the camera as cooled even when that run sent no setpoint.

While a `cool` waits, for example for its `requires`, its summary ends
with `sent no setpoint`. A `cool` that ends that way left the camera as
it was.

A camera can go away while it cools or warms, such as when its driver
restarts or its machine loses power. The action then waits until the
camera is connected and reports a temperature, sends the setpoint again,
and goes on. A `cool` does all of this within its timeout.

A `warm` gives the camera one timeout to come back. If the camera reports
no temperature by then, the action fails, because the sensor may still be
cold. Each warm-up has the full timeout, counted from when the camera is
back, so the time that the camera was away doesn't make the operator
switch the cooler off early. When a camera comes and goes until three
times the timeout has passed, and no warm-up had its full timeout, the
action fails and leaves the cooler on. In both cases `SafeToPowerOff`
stays `False`, and the summary says how to go on.

When a camera's driver restarts, the operator sends it the setpoint
of the camera's first `cool` action again. The `Setpoint` column of
`kubectl get cam` shows that value. The `Activation` step's summary
names each camera that has a cooler and no `cool` action in its
activation.

A `job` is for what the other actions cannot do, such as switching a
dew heater's relay or calling a webhook. The operator creates a
`batch/v1` `Job` in the resource's namespace, owned by the resource,
and the action ends when the `Job` ends: `Done` when it succeeds, and
`Failed` when it fails. A failed action's summary contains the exit
code of the `Job`'s container and the end of its termination message,
at most 300 bytes, such as
`Job observatory-lab-activation-a799431dd4 failed: exit code 3: checking the dew heater`.
The container's `terminationMessagePolicy` is `FallbackToLogsOnError`,
so a script that writes no termination message leaves the end of its
log there instead. When no pod reports how its container ended, such
as after `activeDeadlineSeconds`, the summary contains the `Job`'s own
reason and message. The `Job` runs its pod once, with no retry, and
its `activeDeadlineSeconds` is the action's timeout. When the kubelet
ends the pod for a reason that is not the container's own, such as an
eviction, a preemption, or the node's shutdown, the pod gets the
condition `DisruptionTarget`. The `Job`'s `podFailurePolicy` ignores
that pod, so the `Job` runs a new pod and the action does not fail. Kubernetes
deletes the `Job` an hour after it ends, so you can read its logs for
that hour.

A `deactivation` runs its actions in the order that you give them, also
in the rain. A `job` before the park of a dome or a mount keeps the roof
open until the `job` ends, and longer when it fails. Put the park first
and the `job` after it.

The container runs as user 1000 with no capabilities and the
`RuntimeDefault` seccomp profile, on a read-only root filesystem with
a writable `/tmp`, so the pod meets the `restricted` Pod Security
level. The operator adds the variables below to the container's
environment after the action's own `env`, and replaces a variable of
the same name:

| Variable | Value |
|---|---|
| `LIKEN_OBSERVATORY` | the resource's `Observatory`, such as `lab` |
| `LIKEN_TELESCOPE` | the resource's `Telescope`, for a resource of a telescope |
| `LIKEN_RESOURCE` | the resource, such as `Dome/lab` |
| `LIKEN_TRIGGER` | the trigger, such as `activation` or `triggers[0]` |
| `INDI_HOST`, `INDI_PORT` | the resource's INDI server, such as `lab-observatory.observatory.svc` and `7624` |

The `Job`'s name contains the resource, the trigger, and a hash of
the transition and of the action's position in the run, such as
`observatory-lab-activation-a799431dd4`. When the operator restarts
during a run, it finds the `Job` it created and does not create a
second one. When a run starts again, such as a failed activation
after the retry annotation, the operator deletes the `Job` of the
earlier run and creates a new one.

```sh
kubectl get jobs -n observatory -l observatory.liken.sh/role=job
```

Every action also takes these fields:

- `timeout`, a duration such as `20m`, limits how long the action and
  its waits may take. An action that exceeds it fails. A `warm` has the
  timeout for its waits, and then again for the warm-up. A move whose
  driver doesn't answer at all [fails after 5
  minutes](#moves-that-stop-short), also when the timeout is longer.
- `requires` lists conditions, as `{kind, name, type, status}`, that
  must hold before the action runs. `status` is `"True"` unless you
  set it. The operator waits for each condition until the timeout, and
  the action's summary says what it waits for, such as
  `Waiting for WeatherStation lab Safe=True`. When a [closing
  trigger](#triggers-that-close-the-equipment) keeps the action back after that,
  the operator then waits for the conditions once more. An action that
  requires a `SetUp` can also wait [while the operator doesn't know when the night
  ends](/docs/concepts/how-a-reservation-runs/#requirements-and-dawn).
  `requires` applies only
  to the operator's own actions. When a person moves a mount in KStars,
  only the drivers' park locks can stop the move.
- `after` lists resources, as `{kind, name}`, whose runs in the same
  step must end before this action starts. `{kind: Mount}` with no name means every
  `Mount` in the observatory. A resource with no run in the step is not
  waited for.

A reference with no `kind` refers to the resource itself. A `kind` of
`Observatory` or `Telescope` with no `name` refers to the
`Observatory` or `Telescope` that the resource belongs to. A reference
to a resource that does not exist fails the action, and the message
names the field, such as `after[0]: no Mount north`.

Activation runs the resources in tiers: the `Observatory`, then its
devices, then the `Telescope`, then the telescope's own devices, then
the devices of its trains. Deactivation runs the same tiers in
reverse. The runs within one tier run in parallel. So the dome
unparks before the mount and the mount parks before the dome, with no
`after`. In a deactivation, a failed run holds up no other run, and a
tier starts when each run before it has ended or is at a `warm`. An
`after` that names a resource in a later tier waits until
the action's timeout, and then the action fails.

The observatory's tiers run once, when the first reservation in it
activates, and a later reservation finds those runs `Done`. The tiers run again at deactivation, when the last telescope
in the observatory ends.

A `Telescope` and an `Observatory` report the condition `Active`. A
telescope is `Active` from the start of its reservation's `Activation`
step until the start of its `Deactivation` step. An observatory is
`Active` from the `Activation` step of the first reservation in it
until the `Deactivation` step of the last one. It waits for each
telescope in it to let go of the roof, which a telescope has done when
every action of its deactivation except `warm` has ended, also when one
of them failed. The `Observatory`'s
`Active` message names the reservations that currently hold
telescopes in it, such as `Active for Reservation west-tonight`, and
a change of holders keeps its `lastTransitionTime`. Each run records
in `since` the `lastTransitionTime` of the `Active` transition that
started it, so a trigger runs once for each transition.

A resource's `status.procedures` records the last run of each
trigger: its `trigger`, `since`, `state`, start and stop times,
`summary`, and each action with its state, times, and summary. An action
that moves a device also has `moved`, which [Moves that stop
short](#moves-that-stop-short) explains. The reservation's
`Activation` and `Deactivation` steps copy the actions they waited on
into `status.steps[].actions`, each with its resource, so
`kubectl describe reservation` shows the whole activation. When an
operator restart interrupts a run, the run resumes from its record and
runs each action that is not `Done` again. It never sends a move again
that may have started. A failed action fails its
run and the step, and the later actions of that run don't start. The retry annotation runs a failed run again, and a
run that is `Done` stays `Done`. Each run posts an Event on its
resource when it starts and when it ends: `ProcedureStarted`,
`ProcedureDone`, or the Warning `ProcedureFailed`.

```sh
kubectl get dome lab -n observatory -o jsonpath='{.status.procedures}'
kubectl get rsv east-tonight -n observatory \
  -o jsonpath='{.status.steps[?(@.name=="Activation")].actions}'
```

## Moves that stop short

The operator sends each move of a dome, a mount, or a dust cap once. A
move that started and did not reach its target may have been stopped by
a person who saw something in its way, so the operator never sends it
again by itself. The action fails, and the device's condition
`MoveStopped` turns `True` with the reason `StoppedShort`. While it is
`True`, nothing in the operator moves that device: no activation,
trigger, or deactivation, in this session or in the next. The roof can
be open.

A move also counts as stopped short when the action's timeout ends
before the device reports that it arrived, and when the driver loses
its state during the move and comes back somewhere else.

A move that the driver never answered doesn't count as started, for
example because its machine lost its power just before the operator sent
the move. A driver reports a move as `Busy` as soon as it starts, so the
operator waits at most 5 minutes for the first answer. Then the action
fails, and its summary ends with `its driver never answered, so the move
did not start`. Once the driver has answered, the move has the action's
whole `timeout`. While the driver can still answer, the operator sends
the device no other change. A later action waits up to 5 minutes for
that answer too, and then fails. The operator sends such a move again only when the old
connection or driver has ended, and the driver comes back with no fault
and in the same position as before. A mount that did begin to move, that
you stopped by hand, and whose driver then reports the old position
therefore moves once more, so switch off its motor's power before you
work on it.

These clear the condition:

- You set the annotation `observatory.liken.sh/retry=1` on the device.
  The reason is then `Retried`, and the operator may move the device
  again. It runs the device's failed trigger again if its condition
  still holds.
- The move that stopped ends well after all, because you start it again
  in KStars. The reason is then `MoveCompleted`. When you finish the move
  by hand, set the retry annotation too, because the driver often reports
  no move then. Another move of the same device does
  not clear the condition. When a dome's shutter stopped, the reason is
  `ShutterStoppedShort`, and only a move of the shutter clears it. A
  driver that restarts, or that connects to its hardware again, clears
  nothing, also when it then reports that the device is parked. Neither
  does a move that ends at once, with no `Busy` before it, when it is the
  first report after such a restart. Set the annotation in these cases.

The `MOVE STOPPED` column of `kubectl get` shows the condition for each
`Dome`, `Mount`, and `DustCap`. A `Reservation` has the same column and
condition, and its message names the devices of its telescope and its
observatory that stopped. A device that never stopped short has no
`MoveStopped`. [A device stopped in the middle of a
move](/docs/guides/troubleshoot/#a-device-stopped-in-the-middle-of-a-move)
says what to do.

A driver that refuses a move, such as one that a park lock is
blocking, never started it, so nothing stopped. There is one exception.
When the operator restarts within about a second of the refusal, the
API server may not have it yet, and the next copy of the operator then
reads the move as one that stopped short.

Before the operator sends a move, it writes `moved: true` to the
action's record, with the property that moves and the time in
`sentMove`, and waits until the API server has it. So when the
operator restarts between the two, the next copy knows that the move
may have started. It then reads the device. If the device is still
moving, the operator waits for it. If it is at its target, the action is
`Done`. If it still reports the position that it had before the move, its
driver may not have answered yet, so the operator waits. The wait ends
when the action's timeout, or 10 minutes if that is shorter, has passed
since the move was sent, and at the latest 5 minutes after the operator
started again. After that, and in every other position, the action fails, and the
device counts as stopped short.

Rain can start in that time. A dome that reports that it is parked can
then still open, because the unpark is on its way to the driver. So a
closing trigger or a `deactivation` that finds the device parked isn't
`Done` before that same time. Its summary says, for example, `Waiting
until 2026-12-22T23:10:00Z to see whether Dome lab starts the move to
Unparked that was sent before the operator restarted`. When the device
does unpark, the operator waits for the end of that move and then parks
it. A dome also waits that long before it closes over a mount whose
unpark is on its way. After that time, the position counts, and the
operator doesn't close a roof that you open yourself.

A move that parks or closes waits at most 5 seconds for the API server,
and then the operator sends it anyway, because an open roof in the rain
can't wait. An unpark or an opening always waits. When a person stops a
park or a close, and the operator ends before the API server has `moved`,
the next copy of the operator can send that move once more. If you work
on a roof while the API server is away, switch off the motor's power.

A run that is canceled while its device moves watches the move to its
end. The next run of that device waits for it, because a second change
during a move makes many drivers stop where they are.

## Triggers

A trigger runs its actions once each time its condition changes to
the status it names, while its resource is active. A condition that is
gone while a device is silent, and that comes back with the status it
had, didn't change. The same is true while a driver that has just started
names no position, and the condition is `Unknown` with the reason
`NotReported`. A trigger on `Safe` is different, because `Safe` is
`Unknown` whenever nobody can read the weather. A trigger that only
closes the equipment follows [other
rules](#triggers-that-close-the-equipment). A resource is
active from the end of its activation run until its deactivation
begins. A resource with no activation is active as soon as its
`Telescope` or `Observatory` is `Active`. `when` is
`{kind, name, type, status, for}`, with the same rules as a reference
in `requires`. Each run records the condition's `lastTransitionTime`
in `since`. When the condition already has that status as the
resource's activation ends, the trigger runs then.

While the condition is gone, a run of the trigger that opens or unparks
waits, with a summary such as `Waiting for Dome lab to report Open`. When
the condition comes back with another status, or when no session uses the
device any more, the run is `Skipped`. So a mount doesn't unpark for a
dome that comes back closed.

A mount can stay parked after such a gap. When the dome was silent for
longer than the action's timeout, the run is `Failed`. Set the retry
annotation on the `Mount` to run it again once the dome is back. When the
dome closed and opened again while the operator couldn't read it, the
operator sees no change. The last run is `Done`, and the retry annotation
runs only failed runs, so unpark the mount yourself, such as from KStars.

`for` delays the run until the status has lasted that long, such as
`for: 20m`. If the status changes before then, the trigger does not
run, as with `for` in a Prometheus alert rule. A trigger whose condition
refers to a resource that does not exist records one `Failed` run and
posts one Warning.

A run's record uses `trigger: triggers[0]` as its key, and its
summary starts with the condition, such as
`When WeatherStation lab Safe=False: parked Dome lab`. The run's
Events include the condition too:
`Procedure triggers[0] (WeatherStation lab Safe=False) started: state: Parked`.

A run that has started continues to its end, whatever its condition
does meanwhile. A weather station that flaps, or that reconnects and
reports `Safe` as `Unknown` for a moment, does not stop a park
halfway. Only a trigger that closes the resource, the resource's
deactivation, the operator's stop, or a condition that is gone, as
described above, ends a run. Deactivation ends it as `Skipped` with the reason, and a new
copy of the operator resumes a run that the stop interrupted.

After a restart, the operator writes no status until it has read
each device whose phase is `Connected` from its INDI server, or until
30 seconds have passed. So a restart keeps the `lastTransitionTime` of
each condition, and a trigger does not run again for a transition
that it already handled.

A resource runs one procedure at a time, including its activation and
deactivation, so its device never receives two targets at once. A run
that becomes due while another run of the same resource is in progress
is `Pending`, with a summary such as
`When WeatherStation lab Safe=True for 20m: waiting for the run of triggers[0] (WeatherStation lab Safe=False) to end`.
When the other run ends, the waiting run begins only if its condition
still has the same status and transition time. Otherwise its record is
`Skipped`, with a summary such as
`When WeatherStation lab Safe=True for 20m: WeatherStation lab Safe is no longer True, so the run did not begin`.
A waiting run does not begin either when its resource's deactivation
has begun.

A run that is only waiting doesn't hold up a park. Suppose a mount's
trigger on `Safe` `True` waits for a `SetUp` before it unparks the mount,
and then it rains. The mount's trigger on `Safe` `False` can't start
before the first run ends, and the dome's park waits for the mount. So an
action that waits for its `requires` or its `after` gives up as soon as
one of these waits for its run:

- A run that parks or closes something.
- Any run of a trigger whose condition can be a reason to close, such as
  `Safe` `False`. A park of another resource can come `after` that run.

The run that gave up is `Failed`, with a summary such as
`When WeatherStation lab Safe=True for 20m: state: Unparked: stopped waiting for Observatory lab SetUp=True, because the run of triggers[0] (WeatherStation lab Safe=False) can park or close the equipment and waited for this one`.
When the weather is `Safe` again after the rain, that is a new
transition, and the trigger runs again. A trigger whose own condition
didn't change during the rain, such as one on a `SetUp`, doesn't run
again by itself. Set the retry annotation on its resource to run it. An
action that parks, closes, or warms something keeps waiting, and so does
a `job` in a run that closes the equipment up.

The tiers do not order triggers. To order the runs for one
transition, give a trigger's action an `after`. It waits for the runs
of other resources' triggers on the same condition and status. The trigger does
not wait for a resource that has no such trigger or is not active.

```yaml
kind: Dome
spec:
  triggers:
  - when: {kind: WeatherStation, name: lab, type: Safe, status: "False"}
    run:
    - state: Parked
      after: [{kind: Mount}]
  - when: {kind: WeatherStation, name: lab, type: Safe, for: 20m}
    run: [state: Unparked]
```

### Triggers that close the equipment

A trigger of a device closes the equipment when its `run` has a `state:
Parked` or a `state: Closed`, and no action that opens, unparks, lights,
or cools. A `job` and a `notify` are allowed. The roof depends on such a
trigger, so the operator treats it differently:

- **It is in force in every phase.** It runs from the end of `StartSite`
  for the observatory's devices, and from the end of `Configure` for a
  telescope's, until the step that disconnects the device. That includes
  the activation, the deactivation, and a reservation that is `Failed`.
- **It is tried until the move starts.** When the driver is not
  connected, or a park lock refuses the move, the operator tries again
  after 10 seconds. The wait doubles up to 2 minutes. The operator does
  not wait that long when the device becomes `Ready` or a mount of the
  observatory parks. `attempts` in the run's record counts the tries.
  Only the first failure and the success post an `Event`.
- **A silent mount doesn't delay the dome.** When `after` names a mount
  whose driver is down, and the mount was parked in its [last
  report](/docs/concepts/dome-and-mount-locks/), the dome closes without
  it.
- **A move that started is never sent again.** When the device stops
  before it arrives, its condition `MoveStopped` turns `True`, and the
  roof can stay open until a person has looked. [Moves that stop
  short](#moves-that-stop-short) says how to go on.
- **A `job` or a `notify` runs once.** When a `job` fails, the actions
  after it still run.
- **It goes first.** An activation or another trigger of the device gives
  way to it. When the device is already on its way, the operator waits
  for the end of that move, because a second change can stop the device
  halfway. The run of another trigger ends as `Failed`, and the retry
  annotation starts it again. The activation goes on when the condition no longer holds. A
  mount can then unpark only once the dome is open again. When the dome
  doesn't open within the timeout of that action, the activation fails.
- **It ends when the condition reports the opposite status.** A station
  that goes from `False` to `Unknown` and back to `False` reports the
  same bad weather, and the trigger does not run again for it.

While such a trigger holds, nothing opens or unparks the device. A dome's
trigger also keeps the mounts of its observatory from unparking, and so
does a dome whose `MoveStopped` is `True`. An action that opens or
unparks waits within its timeout, with a summary such as `Waiting for
WeatherStation lab Safe=False to end, because it closes Dome lab`. After
the operator starts, it also waits until the operator has read the
devices.

The [example observatory](/examples/simulators.yaml) declares a whole site this way: the dome
unparks while the weather station reports `Safe`, the mounts unpark,
the cap opens, and the camera cools to -10 °C. When the weather turns
unsafe, or the weather station is silent for 5 minutes, the mounts park
and then the dome parks. After 20 minutes of safe weather the dome
unparks again. At the end, the flat panel's
light goes off, the cap closes, the camera warms to 5 °C, the mounts
park, and the dome parks.

## Testing procedures against the simulators

The INDI server images contain `indi_getprop` and `indi_setprop`.
Because you run them through `kubectl exec`, which needs no shell in
the image, you can drive each simulator from your workstation while a
reservation holds a telescope. The observatory's devices run in the
pod `lab-observatory`, and each telescope's devices run in their own
pod, such as `east-telescope`.

The weather simulator sets `Safe` from its weather parameters, and a
strong wind makes it unsafe. The simulator publishes its parameters
every 60 seconds, so the second command makes it publish them now:

```sh
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_CONTROL.Wind;Gust=40;30"
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_REFRESH.REFRESH=On"
```

The mounts park, and then the dome parks. A calm wind turns the
weather safe again, and the dome unparks after the 20 minutes of the
example's `for`:

```sh
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_CONTROL.Wind;Gust=0;0"
kubectl -n observatory exec lab-observatory -- indi_setprop "Weather Simulator.WEATHER_REFRESH.REFRESH=On"
```

You can park a mount by hand the same way, and read a property with
`indi_getprop`:

```sh
kubectl -n observatory exec east-telescope -- indi_setprop "Telescope Simulator.TELESCOPE_PARK.PARK=On"
kubectl -n observatory exec lab-observatory -- indi_getprop "Weather Simulator.SAFETY_STATUS.*"
```

Read the dome's `status.procedures`, as shown earlier, or its
`Event`s, to see each run start and end:

```sh
kubectl get events -n observatory --field-selector involvedObject.kind=Dome,involvedObject.name=lab
```

The simulators keep their park state in memory, so a device whose
pod restarts comes back unparked, with a dome's shutter in the
simulator's starting state. A real driver reads its park state from
the hardware.
