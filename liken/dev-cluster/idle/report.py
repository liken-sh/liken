"""Read saved boundary samples. The lab runs x86-64 Linux, USER_HZ 100 and 4 KiB pages."""

import json
from collections import Counter, defaultdict
from statistics import mean

from lab import CLUSTER, MACHINE, NODES, TARGET


def component(pid, name):
    if pid == 1:
        return "init"
    # The kernel keeps the first 15 bytes of the executable name in comm.
    for binary in (
        "liken-machine-operator",
        "liken-cluster-operator",
        "liken-logs",
        "containerd-shim",
        "containerd",
        "k3s",
    ):
        if name.startswith(binary[:15]):
            return binary
    return "other"


def snapshot(text):
    if not text.endswith("end\n"):
        raise ValueError("incomplete proc snapshot")
    processes, threads, disks = {}, defaultdict(dict), {}
    data = dict(processes=processes, threads=threads, disks=disks)
    for line in text.splitlines():
        tag, *fields = line.split()
        if tag in ("p", "t"):
            head, rest = line.rsplit(")", 1)
            header, name = head.split("(", 1)
            pid = int(header.split()[-1])
            stat = rest.split()  # state (field 3) is first here
            key = pid, int(stat[19])
            if tag == "p":
                io = header.split()[1:-1]
                if len(io) == 2:
                    io.extend(["-"] * 4)
                processes[key] = dict(
                    name=name,
                    ticks=int(stat[11]) + int(stat[12]),
                    rss_kib=int(stat[21]) * 4,
                    io=io,
                )
            elif "-" not in fields[1:3]:
                threads[int(fields[0])][key] = int(fields[1]), int(fields[2])
        elif tag == "cpu":
            data["ticks"] = sum(int(fields[i]) for i in (0, 1, 2, 5, 6))
            data["steal"] = int(fields[7])
        elif tag == "disk":
            disks[fields[0]] = tuple(map(int, fields[1:]))
        elif tag == "boot":
            data[tag] = fields[0]
        elif tag in ("uptime", "ctxt"):
            data[tag] = float(fields[0])
    if not any(pid == 1 for pid, _ in processes):
        raise ValueError("missing PID 1")
    return data


def guest(before, after):
    a, b = snapshot(before), snapshot(after)
    if a["boot"] != b["boot"]:
        raise ValueError("guest rebooted")
    seconds = b["uptime"] - a["uptime"]
    if seconds <= 0 or b["ticks"] < a["ticks"] or b["steal"] < a["steal"]:
        raise ValueError("guest clock or CPU counter went backwards")
    first, last = a["processes"], b["processes"]
    rows = []
    groups = Counter()
    for key in sorted(first.keys() & last.keys()):
        pid, start = key
        old, new = first[key], last[key]
        if old["name"] != new["name"]:
            continue
        role = component(pid, new["name"])
        ticks = new["ticks"] - old["ticks"]
        if ticks < 0:
            raise ValueError(f"CPU counter went backwards for {key}")
        cost = ticks * 10 / seconds
        groups[role] += cost
        # Only compare counters for surviving threads. Subtracting two
        # totals loses the work of a thread when it exits.
        left, right = a["threads"][pid], b["threads"][pid]
        common = left.keys() & right.keys()
        switches = [
            sum(right[t][i] - left[t][i] for t in common) if common else None for i in (0, 1)
        ]
        io = [int(y) - int(x) if "-" not in (x, y) else None for x, y in zip(old["io"], new["io"])]
        rows.append(
            dict(
                pid=pid,
                start_ticks=start,
                name=new["name"],
                component=role,
                millicores=cost,
                cpu_seconds=ticks / 100,
                rss_kib=new["rss_kib"],
                read_bytes=io[0],
                write_bytes=io[1],
                rchar=io[2],
                wchar=io[3],
                syscr=io[4],
                syscw=io[5],
                matched_threads=len(common),
                voluntary=switches[0],
                involuntary=switches[1],
            )
        )
    busy = (b["ticks"] - a["ticks"]) * 10 / seconds
    disks = a["disks"].keys() & b["disks"].keys()
    io = [
        sum(b["disks"][d][i] - a["disks"][d][i] for d in disks) * 512 if disks else None
        for i in (0, 1)
    ]
    return dict(
        seconds=seconds,
        millicores=busy,
        steal_millicores=(b["steal"] - a["steal"]) * 10 / seconds,
        by_component_millicores=groups,
        unattributed_millicores=busy - sum(groups.values()),
        processes=rows,
        started=len(last) - len(rows),
        exited=len(first) - len(rows),
        context_switches=b["ctxt"] - a["ctxt"],
        read_bytes=io[0],
        write_bytes=io[1],
    )


def samples(text, *, k3s=False):
    result = {}
    for line in text.splitlines():
        if line.startswith(("liken_", "go_", "process_")):
            series, value = line.rsplit(None, 1)
            result[series] = float(value)
    required = {"process_start_time_seconds", "process_cpu_seconds_total", "go_goroutines"}
    if k3s:
        required.add("go_gc_duration_seconds_count")
    elif not any(k.startswith("liken_reconcile_duration_seconds_count{") for k in result):
        raise ValueError("incomplete operator scrape")
    if missing := required.difference(result):
        raise ValueError(f"missing metrics {sorted(missing)}")
    return result


def metrics(before, after, seconds, *, k3s=False):
    first, last = samples(before, k3s=k3s), samples(after, k3s=k3s)
    if first["process_start_time_seconds"] != last["process_start_time_seconds"]:
        raise ValueError("k3s restarted" if k3s else "operator restarted")
    deltas = {}
    for key in sorted(first.keys() | last.keys()):
        if key.split("{")[0].endswith(("_total", "_count", "_sum")):
            if key not in last:
                raise ValueError(f"counter disappeared for {key}")
            delta = last[key] - first.get(key, 0)
            if delta < 0:
                raise ValueError(f"counter reset for {key}")
            deltas[key] = delta
    return dict(
        seconds=seconds,
        deltas=deltas,
        goroutines=last["go_goroutines"],
        millicores=deltas["process_cpu_seconds_total"] * 1000 / seconds,
    )


def compare(control, events, seconds, edits):
    return (events - control) * seconds / (1000 * edits)


def phase(first, last):
    def read(folder, name):
        return (folder / name).read_text()

    nodes = {node: guest(read(first, node), read(last, node)) for node in NODES}
    state = json.loads(read(first, "fleet.json"))
    means, components = {}, {}
    for role in ("leader", "follower"):
        group = [cost for node, cost in nodes.items() if state["nodes"][node]["role"] == role]
        means[role] = mean(row["millicores"] for row in group)
        costs = [row["by_component_millicores"] for row in group]
        components[role] = {
            key: mean(row[key] for row in costs) for key in sorted(set().union(*costs))
        }
    operators = {}
    start = json.loads(read(first, "times.json"))
    end = json.loads(read(last, "times.json"))

    def interval(name, *, k3s=False):
        return metrics(read(first, name), read(last, name), end[name] - start[name], k3s=k3s)

    for path in first.glob("*.prom"):
        pod = state["pods"][path.stem]
        operators[path.stem] = dict(interval(path.name), node=pod["node"], app=pod["app"])
    return dict(
        nodes=nodes,
        mean_millicores=means,
        mean_component_millicores=components,
        operators=operators,
        k3s={n: interval(f"k3s/{n}.prom", k3s=True) for n in NODES},
    )


def differences(control, events, edits):
    comparison = {}
    for section in ("nodes", "operators"):
        for name, event in events[section].items():
            quiet = control[section][name]
            difference = event["millicores"] - quiet["millicores"]
            comparison[name] = dict(
                extra_millicores=difference,
                cpu_seconds_per_edit=compare(
                    quiet["millicores"], event["millicores"], event["seconds"], edits
                ),
            )
    machine = next(
        op for op in events["operators"].values() if op["node"] == TARGET and op["app"] == MACHINE
    )
    cluster = next(op for op in events["operators"].values() if op["app"] == CLUSTER)
    return dict(
        edits=edits,
        comparison=comparison,
        target_watch_passes=machine["deltas"].get('liken_machine_passes_total{cause="watch"}', 0),
        cluster_watch_passes=cluster["deltas"].get('liken_cluster_passes_total{cause="watch"}', 0),
    )
