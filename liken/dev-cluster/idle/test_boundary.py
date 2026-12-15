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
        return (scrape(5) + 'liken_cluster_passes_total{cause="watch"} 5\n').encode()

    with (
        patch("run.kubectl", read),
        patch("lab.kubectl", read),
        patch("run.fleet", ready),
        patch("run.time.monotonic", return_value=50 + index * 10),
    ):
        boundary("test", folder, state)


class Quiet(unittest.TestCase):
    def test_idle_only_creates_unprivileged_probes_and_cleans_up(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        created = []

        def api(*args, **kwargs):
            if args[0] == "create":
                created.append(json.loads(kwargs["stdin"]))

        def sample(run, folder, state):
            collect(folder, int(folder.name == "idle"))

        with (
            patch.dict(os.environ, logs=scratch.name),
            patch.object(sys, "argv", ["idle.sh", "idle"]),
            patch("run.fleet", return_value=preflight(resources())),
            patch("run.boundary", sample),
            patch("lab.kubectl", api),
            patch("run.kubectl") as cleanup,
            patch("run.time.sleep"),
        ):
            main()
        report = json.loads((Path(scratch.name) / "idle/report.json").read_text())
        self.assertEqual(list(report), ["idle"])
        self.assertEqual(len(created), len(NODES))
        self.assertNotIn("SYS_PTRACE", json.dumps(created))
        self.assertEqual(cleanup.call_args.args[0], "delete")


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
