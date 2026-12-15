"""Capture profiles through the named pipes in a lab build."""

import io
import json
import selectors
import subprocess
import tarfile
import time
from pathlib import Path

from lab import CLUSTER, MACHINE, NODES, check, observe, parallel, probe
from report import component, snapshot


def profile_pids(state, node, table):
    expected = ["init"] + [
        p["app"]
        for p in state["pods"].values()
        if p["node"] == node and p["app"] in (MACHINE, CLUSTER)
    ]
    result = {}
    for binary in expected:
        matches = [
            pid
            for (pid, _), proc in table["processes"].items()
            if component(pid, proc["name"]) == binary
        ]
        check(len(matches) == 1, f"{node} expected one {binary}, found {matches}")
        result[binary] = matches[0]
    return result


def check_profiles(run, state):
    def verify(node):
        script = Path(__file__).with_name("snapshot.sh").read_text()
        table = snapshot(observe(run, node, "sh", "-c", script).decode())
        pids = profile_pids(state, node, table)
        observe(
            run,
            node,
            "sh",
            "-ec",
            """
            for pid do
                dir=/proc/$pid/root/run/liken-profile
                test -p "$dir/request" && test -p "$dir/done" || {
                    echo "No profile pipes in $dir. Build with LIKEN_PROFILE=1." >&2
                    exit 1
                }
            done
        """,
            "verify",
            *map(str, pids.values()),
        )

    parallel(verify, NODES)


def request(run, node, pid, seconds):
    # Only the first byte is a receipt. The rest of stdout carries the tar archive.
    script = """
        set -eu
        cd "/proc/$1/root/run/liken-profile"
        test -p request && test -p done || exit 1
        echo "$2" >request
        printf +
        read -r result <done
        test "$result" = ok
        tar -cf - cpu.pprof allocs-before.pprof allocs-after.pprof
    """
    args = probe(
        run,
        node,
        "timeout",
        str(seconds + 30),
        "sh",
        "-c",
        script,
        "capture",
        str(pid),
        str(seconds),
    )
    return subprocess.Popen(["./kubectl", *args], stdout=subprocess.PIPE, bufsize=0)


def await_receipts(clients, times, deadline):
    with selectors.DefaultSelector() as pending:
        for name, client in clients.items():
            pending.register(client.stdout, selectors.EVENT_READ, name)
        while pending.get_map():
            ready = pending.select(deadline - time.monotonic())
            if not ready:
                waiting = [key.data for key in pending.get_map().values()]
                raise TimeoutError(f"waiting for profile requests from {waiting}")
            for key, _ in ready:
                check(key.fileobj.read(1) == b"+", f"{key.data} did not acknowledge the request")
                times[key.data]["acknowledged"] = time.monotonic()
                pending.unregister(key.fileobj)


def capture_profiles(run, folder, state, seconds, trigger):
    clients, times = {}, {}
    start = time.monotonic()
    try:
        for node in NODES:
            table = snapshot((folder / node).read_text())
            for binary, pid in profile_pids(state, node, table).items():
                name = f"{node}-{binary}"
                times[name] = dict(requested=time.monotonic())
                clients[name] = request(run, node, pid, seconds)
        await_receipts(clients, times, start + 30)
        # A signal interrupts the edit loop on the main thread. No worker
        # can write the annotation again after cleanup removes it.
        trigger(start + seconds)
        for name, client in clients.items():
            data, _ = client.communicate(timeout=start + seconds + 60 - time.monotonic())
            check(client.returncode == 0, f"profile capture failed for {name}")
            times[name]["received"] = time.monotonic()
            dest = folder / name
            dest.mkdir()
            with tarfile.open(fileobj=io.BytesIO(data)) as archive:
                for file in ("cpu.pprof", "allocs-before.pprof", "allocs-after.pprof"):
                    (dest / file).write_bytes(archive.extractfile(file).read())
    finally:
        for client in clients.values():
            if client.poll() is None:
                client.kill()
        for client in clients.values():
            client.stdout.close()
            client.wait(timeout=2)
        (folder / "profile-times.json").write_text(json.dumps(times, indent=2))
