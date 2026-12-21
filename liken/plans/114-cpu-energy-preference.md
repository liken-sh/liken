# 114, Choose a CPU energy preference for each machine

Milestone 114. Proposed on 2026-12-21. Nothing is built.

A machine that spends most of its time idle may still need short
bursts of CPU performance. Writing `balance_power` to Linux's
[energy preference](https://docs.kernel.org/admin-guide/pm/intel_pstate.html)
lets the processor favor efficiency while keeping turbo available.
A manual write lasts only until the driver resets the policy or the
machine reboots.

## What to declare

A `Machine` will accept one optional preference for all its CPUs.

```yaml
spec:
  cpu:
    energyPerformancePreference: balance_power
```

The field will accept `performance`, `balance_performance`,
`balance_power` or `power`. The operator will leave the governor,
frequency limits, turbo and firmware thermal controls alone. A
frequency cap would also limit bursts. The preference is a hint,
so it cannot guarantee a particular temperature or power draw.

## When the preference takes effect

Linux exposes the preference through `sysfs`, outside the `/proc/sys`
tree that `spec.sysctls` manages. The existing `machine-operator`
already watches the `Machine` and can write host `sysfs` attributes.
A separate privileged `DaemonSet` would duplicate that access.

After each boot the kernel's initial setting will stand until the
operator can read the `Machine` from the API. The host will classify
the preference as a live setting. An edit will take effect without
restarting k3s or rebooting. Applying the preference will leave
unrelated staged changes pending until they take effect.

Removing the field will stop writes and clear the preference status
and condition. The current values will remain until Linux or another
writer changes them. At the next boot Linux will choose again.

The operator will open its watches before the first read. The
hardware watch currently drops CPU `online` and `offline` events.
Both will wake the operator so it can check the policies that are
active after the change. The operator will read the policies again
after a watch restarts and check for drift on each pass.

Several CPUs can share a
[CPUFreq policy](https://docs.kernel.org/admin-guide/pm/cpufreq.html).
The operator will visit each active `policyN` under
`/sys/devices/system/cpu/cpufreq/` once per check. Before writing
anything it will read each `energy_performance_preference` and check
that every `energy_performance_available_preferences` lists the
requested name. The operator will skip all writes if it finds no
active policies, cannot read an attribute or finds a policy that
does not support the request.

The operator will write only values that differ and read every policy
back. Linux can reject a write after earlier writes succeeded. The
operator will leave those changes in place, report each value it can
read in `status.cpu.energyPerformancePreferences` by policy name and
retry transient failures with backoff.

`CPUEnergyPreferenceApplied` will be true only when every policy
matches. Otherwise it will be false and report the request, the
affected policies and their values or errors. If Linux exposes no
policies it will say so. Condition transitions will post
`Event`s. The condition will be advisory so an unsupported preference
cannot block boot, change `Ready` or hold up another machine's reboot.

## How we will check it

Fixtures will cover shared policies, mixed support, partial writes,
readback mismatches and recovery after hotplug. Tests will send both
CPU events through the hardware watch. A lab guest without
CPUFreq will stay ready and report the unsupported request. On
supported hardware we will compare every policy with status after a
live edit and a reboot. We will check that turbo and the governor
stay unchanged and that removal lets a manual edit stand. An edit
or removal on a converged machine will leave `SpecConverged` and
`Ready` true and request no reboot turn.

We will run the same workload before and after setting `balance_power`
and compare fan speed and task completion time at similar CPU load.
