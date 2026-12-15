"""Take boundary readings while the probes sleep through the measured intervals."""

import json
import os
import secrets
import signal
import sys
import time
from pathlib import Path

from lab import (
    CLUSTER,
    MACHINE,
    NODES,
    TARGET,
    check,
    edits,
    fleet,
    kubectl,
    observe,
    parallel,
    probes,
)
from profiles import capture_profiles, check_profiles
from report import differences, phase, samples, snapshot


def boundary(run, folder, baseline):
    (folder / "k3s").mkdir(parents=True)
    state = fleet(folder)
    check(baseline == state, f"fleet changed, see {folder}/fleet.json")
    script = Path(__file__).with_name("snapshot.sh").read_text()

    def capture(target):
        source, name = target
        start = time.monotonic()
        if source == "proc":
            raw = observe(run, name, "sh", "-c", script)
            path = folder / name
        elif source == "k3s":
            raw = kubectl("get", "--raw", f"/api/v1/nodes/{name}/proxy/metrics")
            path = folder / "k3s" / f"{name}.prom"
        else:
            url = f"/api/v1/namespaces/liken-system/pods/{name}:9200/proxy/metrics"
            raw = kubectl("get", "--raw", url)
            path = folder / f"{name}.prom"
        midpoint = (time.monotonic() + start) / 2
        if source == "k3s":
            raw = b"".join(
                line
                for line in raw.splitlines(keepends=True)
                if line.startswith((b"go_", b"process_"))
            )
        path.write_bytes(raw)
        if source == "proc":
            snapshot(raw.decode())
        else:
            reading = samples(raw.decode(), k3s=source == "k3s")
            if source == CLUSTER:
                check(
                    'liken_cluster_passes_total{cause="watch"}' in reading,
                    f"{name} did not expose the cluster watch pass counter",
                )
        return str(path.relative_to(folder)), midpoint

    targets = [(source, node) for node in NODES for source in ("proc", "k3s")]
    targets += [
        (pod["app"], name)
        for name, pod in state["pods"].items()
        if pod["app"] in (MACHINE, CLUSTER)
    ]
    times = dict(parallel(capture, targets))
    (folder / "times.json").write_text(json.dumps(times, indent=2))


def drill(folder, config):
    mode, run = config["mode"], config["run"]
    warm, idle, window = config["warmup"], config["idle"], config["window"]
    count, seconds = config["edits"], config["profile"]
    intervals = []
    if mode in ("measure", "idle"):
        intervals.append(("idle", idle))
    if mode == "measure":
        intervals.extend([("control", window), ("events", window)])
    key = f"liken.sh/{run}"
    annotated = False
    state = fleet(folder)
    print(f"Starting {run}, results in {folder}")
    try:
        lifetime = 600 + warm + seconds + sum(duration for _, duration in intervals)
        probes(run, lifetime, seconds)
        if seconds:
            check_profiles(run, state)
        print(f"Warming up for {warm}s")
        time.sleep(warm)
        previous = folder / "start"
        boundary(run, previous, state)
        report = {}
        for label, duration in intervals:
            print(f"{label} for {duration}s")
            if label == "events":
                annotated = True
                edits(folder, key, duration, count)
            else:
                time.sleep(duration)
            current = folder / label
            boundary(run, current, state)
            report[label] = phase(previous, current)
            print("Mean millicores", report[label]["mean_millicores"])
            previous = current
            (folder / "report.json").write_text(json.dumps(report, indent=2))
        if mode == "measure":
            report["difference"] = differences(report["control"], report["events"], count)
            (folder / "report.json").write_text(json.dumps(report, indent=2))
            delta = report["difference"]
            check(
                delta["target_watch_passes"] > 0, "machine operator saw no watch passes after edits"
            )
            check(
                delta["cluster_watch_passes"] > 0,
                "cluster operator saw no watch passes after edits",
            )
        if seconds:
            print(f"Profiling for {seconds}s")

            def trigger(earliest_end):
                nonlocal annotated
                if mode == "profiles-events":
                    # The target takes a heap sample before starting its CPU profile.
                    time.sleep(1)
                    duration = min(seconds - 2, earliest_end - time.monotonic())
                    check(duration >= count, "too little overlap for profile edits")
                    annotated = True
                    edits(folder, key, duration, count)

            capture_profiles(run, previous, state, seconds, trigger)
            boundary(run, folder / "finish", state)
    finally:
        try:
            if annotated:
                kubectl("annotate", "machine", TARGET, key + "-")
        finally:
            kubectl(
                "delete",
                "-n",
                "default",
                "pods",
                "-l",
                f"liken.sh/idle={run}",
                "--timeout=30s",
                timeout=40,
            )


def main():
    logs = Path(os.environ["logs"])
    check(
        logs.is_absolute()
        and logs.is_dir()
        and not logs.resolve().is_relative_to(Path.cwd().parents[1]),
        "set logs to an absolute directory outside the repository",
    )
    folder = logs / "idle"
    mode = sys.argv[1] if len(sys.argv) == 2 else "measure"
    check(
        len(sys.argv) <= 2 and mode in ("measure", "idle", "profiles", "profiles-events"),
        "usage: idle.sh [idle|profiles|profiles-events]",
    )
    defaults = dict(WARMUP=300, IDLE=3600)
    if mode != "idle":
        defaults.update(WINDOW=300, EDITS=30, PROFILE=60)
    config = {name.lower(): int(os.getenv(name, value)) for name, value in defaults.items()}
    check(
        all(1 <= value <= 7200 for name, value in config.items() if name != "profile")
        and 0 <= config.get("profile", 0) <= 600,
        "invalid duration or edit count",
    )
    if mode in ("profiles", "profiles-events"):
        check(config["profile"] > 0, "need PROFILE for profile modes")
    if mode in ("measure", "profiles-events"):
        span = config["window"] if mode == "measure" else config["profile"] - 2
        check(config["edits"] <= span, "allow at least one second per edit")
    if mode == "idle":
        config.update(profile=0, window=0, edits=0)
    config.update(mode=mode, run=f"idle-{secrets.token_hex(6)}", started=time.time())
    folder.mkdir()
    (folder / "run.json").write_text(json.dumps(config, indent=2))
    drill(folder, config)


if __name__ == "__main__":
    os.umask(0o077)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
    main()
