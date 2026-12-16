import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from lab import NODES
from report import phase
from run import boundary, main
from test_lab import preflight, resources
from test_report import scrape, snapshot


def collect(folder, index):
    state = preflight(resources())

    def ready(directory):
        (directory / "fleet.json").write_text(json.dumps(state))
        return state

    def read(*args):
        if args[0] == "exec":
            return snapshot(100 + index, 200 + index, 10).encode()
        if args[2] in {f"/api/v1/nodes/{n}/proxy/metrics" for n in NODES}:
            return f"""# TYPE go_goroutines gauge
go_goroutines 60
process_start_time_seconds 50
process_cpu_seconds_total {5 + index * 2}
go_gc_duration_seconds_count {100 + index}
go_cpu_classes_gc_total_cpu_seconds_total {3 + index}
kubelet_node_name 1
""".encode()
        kind = "cluster" if "cluster-operator" in args[2] else "machine"
        return (scrape(5) + f'liken_{kind}_passes_total{{cause="watch"}} 5\n').encode()

    with (
        patch("run.kubectl", read),
        patch("lab.kubectl", read),
        patch("run.fleet", ready),
        patch("run.time.monotonic", return_value=50 + index * 10),
    ):
        boundary("test", folder, state)


class Measurement(unittest.TestCase):
    def measure(self, *args, profile="0"):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.created = []

        def api(*command, **kwargs):
            if command[0] == "create":
                self.created.append(json.loads(kwargs["stdin"]))
            if command[0] == "annotate":
                key, value = command[4].split("=")
                meta = dict(annotations={key: value}, resourceVersion="42")
                return json.dumps(dict(metadata=meta)).encode()

        def sample(run, folder, state):
            collect(folder, ("start", "idle", "control", "events").index(folder.name))

        with (
            patch.dict(os.environ, logs=scratch.name, PROFILE=profile, EDITS="1"),
            patch.object(sys, "argv", ["idle.sh", *args]),
            patch("run.fleet", return_value=preflight(resources())),
            patch("run.boundary", sample),
            patch("lab.kubectl", api),
            patch("run.kubectl") as cleanup,
            patch("run.time.sleep"),
        ):
            main()
        self.assertEqual(cleanup.call_args.args[0], "delete")
        self.folder = Path(scratch.name) / "idle"
        return json.loads((self.folder / "report.json").read_text())

    def test_acknowledged_annotation_can_leave_both_operators_asleep(self):
        delta = self.measure()["difference"]
        edits = json.loads((self.folder / "edits.jsonl").read_text())
        self.assertEqual(edits["resourceVersion"], "42")
        self.assertEqual(delta["target_watch_passes"], 0)
        self.assertEqual(delta["cluster_watch_passes"], 0)

    def test_idle_only_creates_unprivileged_probes_and_cleans_up(self):
        report = self.measure("idle", profile="60")
        self.assertEqual(list(report), ["idle"])
        self.assertEqual(len(self.created), len(NODES))
        self.assertNotIn("SYS_PTRACE", json.dumps(self.created))


class Boundary(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.first, self.last = Path(scratch.name) / "start", Path(scratch.name) / "idle"
        collect(self.first, 0)
        collect(self.last, 1)

    def test_k3s_cpu_and_collections_do_not_count_as_operator_work(self):
        report = phase(self.first, self.last)
        self.assertEqual(len(report["operators"]), 6)
        self.assertEqual(sorted(report["k3s"]), NODES)
        result = report["k3s"]["node-1"]
        self.assertEqual(result["millicores"], 200)
        self.assertEqual(result["deltas"]["go_gc_duration_seconds_count"], 1)
        self.assertEqual(result["deltas"]["go_cpu_classes_gc_total_cpu_seconds_total"], 1)

    def test_only_runtime_series_are_saved_from_node_metrics(self):
        saved = (self.last / "k3s/node-5.prom").read_text().splitlines()
        self.assertEqual(len(saved), 5)
        self.assertTrue(all(line.startswith(("process_", "go_")) for line in saved))


if __name__ == "__main__":
    unittest.main()
