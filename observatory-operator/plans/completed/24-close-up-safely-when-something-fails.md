# 24, Close up safely when something fails

Proposed on 2026-12-22. Built on 2026-12-22. The unit tests under
"Proof" pass. Three of the four drills there passed on 2026-12-22, two of
them with builds from before the last changes. The fourth, a node that
loses its power, has not run since those changes.

## The problem

A normal night ends well: the cameras warm, the mount parks, and the
dome closes. A review of the operator on 2026-12-22, at `8cfe3a02e`,
looked at the nights that aren't normal. When one thing failed while
the operator was closing up, it often recorded the failure and waited
for a person, with the mount unparked and the roof open. Unit tests
against the fake INDI servers reproduced each of these:

- **The dome can close on a mount that nobody parked.** Deactivation
  skips a device that isn't connected. When the mount is the device
  that lost its connection, its park is `Skipped`, the `Deactivation`
  step is `Done`, and `SafeToPowerOff` is `True`.
  `parkedByDeactivation` in `locks.go` reads that finished step as a
  parked mount. When the observatory's other telescope ends, the dome
  parks.
- **A camera can lose its power while it is cold**, by the same skip.
- **The first failure ends deactivation.** A dust cap that sticks, or
  an exposure that doesn't abort, leaves the mount and the dome where
  they were. The mount's triggers are already off, so rain can't park
  it, and the lock then refuses the dome's park.
- **A park for bad weather is tried once.** If the dome's driver is
  reconnecting at that moment, or a mount is still moving, the run
  fails. The roof stays open until a person sets the retry annotation.
- **A dome that opened and then failed a later activation action
  ignores the weather**, because its triggers start only after its
  activation ends well.
- **Rain that starts while a camera warms waits for the camera.** The
  dome parked 9 minutes and 30 seconds after the rain in the test.
- **A weather station that stops answering closes nothing.** Its `Safe`
  condition disappears, so a trigger on `status: Unknown` never fires,
  although the CRD accepts one.
- **A pod that never stops holds the reservation open.** A pod of a
  lost node stays `Terminating`. While the runner waits for it, it
  reads neither `spec.end` nor a delete.
- **A driver that misses one `CONNECT` after its pod restarts stays
  disconnected**, because the operator sends it once.
- **An operator that was down for longer than a step's limit fails that
  step when it returns**, before it reads any device.
- **A telescope that never started holds the roof open.** When the pod of
  a second telescope's mount never became ready, its silent mount
  counted as unparked, and the dome refused to park in the rain.
- **Deleting a mount whose park failed unlocks the dome.** Its driver
  stops, and the dome then parks over it.
- **A weather station with a fault hides its danger.** While its phase is
  `Error`, its `Safe` condition is gone, although the driver reports
  danger.

`astrophotography-operator`'s [plan
05](../../../astrophotography-operator/plans/05-reservations-on-demand.md)
will create reservations with nobody watching, so this plan comes
before it.

## The design

[Plan 13](13-procedures-on-conditions.md) stays: an owner
states each procedure, and the operator invents none. What changes is
how hard the operator tries to run the ones that close things.

### A closing action

An action is a *closing action* when it leaves the equipment safe to
leave alone: `state: Parked`, `state: Closed`, `state: Dark`, and
`warm`. Every other action, `job` and `notify` included, isn't one. A
*closing trigger* is a trigger whose `run` has a `state: Parked` or a
`state: Closed`, and nothing that opens, unparks, lights, or cools.
The CRDs get no new field for this. The names of the target states
already say which is which.

### A move that started is never repeated

A move that stops short is one that a person may have stopped, with a
hand or a ladder in the roof. So the operator never sends that device
another move until a person says so. A roof that jams in the rain stays
open until someone comes, and the maintainer chose that on 2026-12-22
over the risk to a person.

- **A move counts as started from the moment the operator may have sent
  it.** The run records it in the action's new field `moved`, and the
  operator waits until the API server has that record before it sends the
  change. So an operator that restarts between the two errs toward "it
  may have moved". A park or a close waits at most 5 seconds for the
  API server and is then sent without the record, because the operator
  exits about 15 seconds after it loses the API server, and nothing would
  close the roof then. When the driver refuses the change, nothing moved,
  and the operator removes `moved` again. An operator that restarts in
  the second after the refusal, before the API server has that, reads
  the refused move as one that stopped short. That is accepted.
- **A move that the driver never answered hasn't started.** The
  maintainer decided this on 2026-12-22, after a drill in which a mount
  lost its power in the rain and the roof stayed open for a stop that
  nobody had made. The operator sends the change again only when the
  driver sent no update at all after it, the connection or the driver
  that got it has ended, and the driver comes back with no fault and the
  same position as before. Everything else counts as started, and so does
  a move that an operator restart interrupted. One risk remains: a mount
  that did begin to move, that someone stopped by hand, and whose driver
  then reports the old position, moves once more.
- **A driver has 5 minutes to answer a move.** An action's timeout
  includes its waits for safe weather, so a mount's unpark can have a
  timeout of 2 hours. A mount whose driver hung would hold the dome open
  in the rain that long, because the dome waits for an unpark that is
  under way. So the wait for the first answer has its own limit, counted
  from the send. When it ends, the action fails as unanswered, and the
  mount gets no other change while the driver can still answer. A later
  run waits 5 minutes for that answer too, so the dome closes about 10
  minutes after the rain began at the latest. A move that the driver
  reports as `Busy` keeps the action's whole timeout, because a slow roof
  can need it.
- **A started move that ends anywhere but at its target sets the
  device's `MoveStopped` condition to `True`**, with a Warning `Event`
  that says how to clear it. While it is `True`, no activation,
  deactivation, or trigger moves that device. Each fails at that action
  and names the condition. The next night's reservation does the same.
- **A person clears it** with the `observatory.liken.sh/retry`
  annotation on the device. It also clears when the move that stopped
  ends well after all, from any client or by hand, because the person
  then has the device in hand. A move of the dome's shutter doesn't clear
  a stop of the dome itself, and a driver that restarts clears nothing.
- **A lost connection during a move isn't the end of it.** When the
  driver returns and still reports `Busy`, or reports the target, the
  operator reads that, as it does after a restart.
- **A position doesn't count while an interrupted move can still
  start.** A driver can take seconds to answer an unpark, and the operator
  can restart in that time. A dome that reports `Parked` then opens a
  moment later, in the rain. So the run that finds it parked watches it
  for the timeout of the action that sent the unpark, or 10 minutes if
  that is shorter, counted from the send, but at most 5
  minutes after the operator started, lets the move end if it starts, and
  then parks the device. The dome waits as long for a
  mount in that state. `moved` stays in the record until the move is
  judged, so this also holds after a second restart. The record's
  `sentMove` has the time of the send, which can be long after the
  action's start, and the property that moves. A dome has two, and the
  summary can't tell which one was sent, because each restart writes a new
  summary. When two runs moved the device, such as an activation and
  the closing trigger that then parked it, only the later move can still
  be under way, so the earlier run doesn't take the new position for a
  stop. After that time
  the position counts, and a person who opens the roof isn't overruled.

This applies to every `state` action on a `Dome`, a `Mount`, a
`DustCap`, and any other device that moves.

### A closing trigger waits for its chance

- **It is retried until its move starts.** A run that failed before its
  device moved, because the driver wasn't connected or a lock refused
  the change, runs again while the condition holds. It runs again when
  the device becomes `Ready` or a mount's `Parked` condition turns `True`, or
  after 10 seconds, whichever is first. The wait doubles to a limit of
  2 minutes, and `status.procedures[].attempts` counts the tries, so an
  operator that restarts continues the same wait. Only the actions that
  aren't `Done` run again.
- **A `job` or a `notify` in such a trigger runs once**, and its failure
  doesn't stop the closing actions after it.
- **It ends when the condition reports the opposite status.** `Unknown`
  between two reports of `False` neither ends it nor starts it again.
- **It is in force while a session has the device connected**, from the
  end of `Configure`, or of `StartSite` for the observatory's devices,
  until the session disconnects the device. That includes
  deactivation, and a reservation that is `Failed`. Every other trigger
  keeps plan 13's rule, so nothing reopens a roof during deactivation.
- **Nothing opens against it.** An action that opens or unparks a device
  doesn't start while a closing trigger of that device holds, or before
  the operator has read the device's conditions once. A closing trigger
  of a dome also keeps each mount of its observatory from unparking, and
  so does a dome whose `MoveStopped` is `True`. An activation
  waits there as it waits for a `requires`. When a closing trigger fires
  while an opening move is under way, the operator watches that move to
  its end, because a second change can stop a roof or a mount halfway.
  Then it closes. The activation goes back to waiting and isn't
  finished.

The retries post one `Event` when the first run fails and one when a
later run succeeds. The attempts between them go to the log.

### A condition that comes back unchanged is no change

Decided on 2026-12-22. While nobody can read a device, its state
conditions leave its status, and `status.lastReported` keeps the type, the
status, and the transition time of each one. A condition that comes back
with the same status gets its old transition time, so a trigger that
already ran for it doesn't run again: a mount that a person parked would
otherwise unpark because a dome was silent for 20 seconds. Nothing else
reads the entries. An operator that finds a silent device with no entry,
after an upgrade in the gap, doesn't open or unpark for the condition
again.

A driver that has just started and names no position yet reports nothing,
so the entry stays until it does. `Safe` is the exception, because
`Unknown` is a reason to close. A run that waits for such a condition is
`Skipped` when the condition comes back with another status, and when no
session has the device any more.

The price is a mount that can stay parked. When a dome was silent for
longer than the action's timeout, the run is `Failed`, and the retry
annotation on the `Mount` runs it again. When the dome closed and opened
while nobody could read it, the last run is `Done`, and nothing runs it
again.

### A silent weather station is `Unknown`

While a session has a `WeatherStation` placed on its server, the
station has a `Safe` condition. It is `Unknown`, with the reason
`NotConnected`, when the driver isn't connected, and `Unknown` with the
reason `NotReported` when the driver reports no weather state. So an
owner can write `when: {kind: WeatherStation, name: lab, type: Safe,
status: Unknown, for: 5m}` to close the roof on a station that went
quiet. The example observatory and the guide do this. The operator
doesn't do it by default, because an owner with no roof has nothing to
close. A trigger or a `requires` that asks for `True` or `False` reads
`Unknown` as neither.

A device in `Error` keeps the conditions that its driver reports, so a
fault can't hide a `Safe` that is `False`. When the station's pod isn't
ready, `Safe` is `Unknown`, whatever its last report was.

### Deactivation attempts everything

- `StopWork` and `Deactivation` attempt every action of every tier. A
  `StopWork` that fails doesn't keep `Deactivation` from running, in the
  same run or after a restart. An action that fails doesn't stop another
  resource's actions, or a later tier. Within one resource, a failed
  action still ends that resource's list, because the list is the
  owner's order.
- `StopWork` aborts the devices at the same time, each with its own
  limit, so a camera that doesn't answer can't use up the mount's time.
- The dome's lock stays the judge of whether the roof can close. If the
  mount didn't park, the driver refuses the dome, as today.
- When every action has ended, a step with a failure is `Failed`, and
  its summary names each failure. The steps after `Deactivation` don't
  run, so the devices keep their connection and their power, and closing
  triggers stay in force.
- The cameras warm at the same time as the mount parks. Neither the
  mount's tier nor the dome's waits for a `warm`, and `Disconnect` does.
- A telescope has let go of the roof when each of its actions except
  `warm` has ended, also when its reservation is `Failed` and also after
  a restart. Another telescope can then end its own night.

### A device that the session connected isn't skipped

Deactivation skips a device only when the session never connected it.
For one that the session connected, the operator tries to connect it
again within the action's timeout, and the action fails if it can't.

- `SafeToPowerOff` is `True` when every deactivation action is `Done`,
  or is `Skipped` on a device that the session never connected. A `warm`
  on a camera with no cooler is `Done`.
- **The last report of a silent mount counts.** The maintainer decided
  this on 2026-12-22. A mount that last reported `Parked` and then goes
  silent counts as parked, so the dome may close over it. One that was
  unparked or moving, or that has an unpark on its way to it, keeps the
  roof open. The risk that remains: someone can have moved the mount with
  its hand controller or another INDI client after the last report, and the
  roof then closes over it.
- **A mount that never reported stops holding the dome** when its session never
  connected it, when its own `Parked` run is `Done`, or when its
  deactivation ended and never asked it to park. The second replaces
  today's rule, which reads the end of the whole step.
- **A mount that a person deletes stays in the lock** until its park is
  `Done` or a person removes its finalizer.
- `StopSite` reads the dome before it stops the observatory's devices.
  When the dome isn't parked, is moving, has an open shutter, or doesn't
  answer, and its deactivation asks for `Parked`, `StopSite`
  runs the observatory's deactivation. If that fails, the step fails and
  says so, and the outputs stay on. This settles the open problem "A
  reservation removed by hand can leave the dome unparked", which part
  one deleted. A retry of the step first switches on the outputs that an
  earlier try switched off, and no others, because a person can have
  switched the dome off to work on it.

- **The operator remembers how a mount was left.** The `Mount`'s
  `status.lastPark` keeps the last park state that its driver reported,
  because the driver stops with its session. `status.lastObservatory`
  keeps where that was. A mount that was left unparked holds the domes of
  that observatory open, also after its reservation or its `Telescope` is
  gone. A stored `Parked` counts only while the operator can't read the
  driver, and it goes away when a connected driver defines no
  `TELESCOPE_PARK`. It can be out of date when another client unparks the
  mount while the API server is away, and both the operator and the driver
  then end.
- **A dome needs a trigger for the rain.** When a mount's pod is gone at
  the end of a session and no trigger closes the dome, `StopSite` closes it
  only after the mount's park has timed out, 10 minutes by default.
- **`Disconnect` doesn't let go of an unparked mount.** Another client can
  unpark a mount after its park. When its deactivation parks it and it
  isn't parked, the step fails, and the mount keeps its connection and
  its power until a person has parked it.

### The end of a reservation is never behind other work

- The steady work of a `Ready` reservation runs under a context that
  ends at `spec.end`, at a delete, and at an operator stop.
- A pod that is `Terminating` is a reason to look again when the pod
  watch reports a change. The runner doesn't wait for it, and doesn't
  hold the site's lock meanwhile.
- Deactivation doesn't wait for a pod that never stops before it parks
  what it can reach. `StopDevices` still reports such a pod.

### One attempt becomes several

- One loop keeps each connected device of a session connected, in every
  phase, `Failed` included. A device that didn't connect is asked again,
  with a wait that doubles from 10 seconds to 2 minutes. To connect is
  the whole of it: `CONNECT`, the device's settings, a mount's location
  and time, the dome's policies, and then the park locks. Nothing moves
  a device before that is done, because a dome that has lost its
  policies closes on a mount that isn't parked.
- A `DOME_POLICY` write that timed out or lost its connection is tried
  again the same way. A write that the driver refused with an `Alert`
  isn't, until the policy or the driver changes. This settles the open
  problem "A failed `DOME_POLICY` write is not retried", which part one
  deleted.
- A step that an operator restart interrupted keeps its original
  deadline, or gets one minute from the restart if that is later.

## Set aside

- **A new safety field on `Dome` and `Mount`**, such as
  `closeWhenUnsafe`. It would be a second way to state what a trigger
  states, and plan 13 removed flags of that kind.
- **Repeating a move that stopped short**, with a limit or until a
  person holds it. The first draft did this. A person's Abort would
  hold for 10 seconds, and a jammed motor would be driven all night.
- **Retrying every trigger.** A webhook that fails would be called
  through the night, and a roof that failed to open is a reason for a
  person to look.
- **Closing the roof on a silent station by default.** The operator
  would invent a procedure. The example shows it, and an owner copies
  it.
- **Parking a mount by moving it when its driver is gone.** Nothing can
  do that. The reservation is `Failed`, and `AttentionNeeded` tells a
  person.

- **Ending `Safe` when the readings are old.** In a drill on 2026-12-22,
  a weather driver that was stopped with `SIGSTOP` kept `Safe` at `True`
  and the roof open for the 240 seconds that the drill watched, and
  nothing in the operator ends that. The same goes for a driver that
  can't read its station, because libindi then leaves `SAFETY_STATUS` as
  it was. The operator could have reported `Unknown` after three missed
  updates. The maintainer decided on 2026-12-22 to leave it, and the
  guide tells the owner.

- **Closing for rain that the API server hasn't stored.** While the API
  server refuses status writes, a closing trigger doesn't see new rain,
  and the dome stays open. The operator could have acted on the condition
  that it failed to write. The maintainer set that aside on 2026-12-22,
  because Kubernetes is the system of record. In a test on that day, the
  dome stayed open for the 30 minutes that the test watched while a
  session was activating, while it was `Ready`, after a failed activation,
  and after a failed `StopSite`. During `Deactivation` and `StopDevices`
  it closed, but only because the end of the session parks it.

Some limits stay:

- While the operator or the API server is down, no trigger runs, and the
  equipment stays as it is.
- A mount that reports `Busy` forever keeps the dome open, because the
  dome's lock refuses to close over a moving mount.
- When a driver gives its first answer more than 5 minutes after an
  operator restart, the action that sent the move has failed, and the
  operator doesn't send the device that move again. After an unpark in the
  rain, the roof then stays open until a person acts.

## Proof

Each item of "The problem" has a unit test that fails today. The tests
run on the fake INDI servers in a `synctest` bubble, and each states
the safe outcome: what the mount and the dome report an hour later. The
fake dome obeys the park lock as libindi's dome does.

Four drills with the simulators cover what the fakes can't: a weather
simulator that turns unsafe while the dome's pod restarts, a node that is
powered off while a reservation is `Ready`, a dust cap that is made to
fail at the end of a reservation, and an `Abort` from another INDI client
while the dome closes for rain.

The first, third, and fourth passed on 2026-12-22. The fourth passed again
with the finished build, on the testbed, in a night that also had rain, an
operator that was killed during a park, and a mount whose driver ended
during its park. The second ran on the
same day with a build of the first part of this plan. The operator didn't
notice that the node was gone, and the roof stayed open in the rain until
a person acted. The limit on silent connections, the moves that have no
answer, and the rule for silent mounts come from that drill. It has not
run again with them.
