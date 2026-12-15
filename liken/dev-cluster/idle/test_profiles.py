import io
import json
import os
import signal
import tarfile
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

from lab import NODES, edits
from profiles import capture_profiles
from test_report import snapshot


class Profiles(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(scratch.name)
        self.folder = Path(scratch.name)
        for node in NODES:
            Path(node).write_text(snapshot(10, 20, 5))
        with tarfile.open("response.tar", "w") as archive:
            for name in ("cpu.pprof", "allocs-before.pprof", "allocs-after.pprof"):
                info = tarfile.TarInfo(name)
                info.size = 1
                archive.addfile(info, io.BytesIO(b"x"))

    def capture(self, trigger, *, wait=False):
        # A client blocked after acknowledging its request must exit on interruption.
        client = Path("kubectl")
        client.write_text(
            '#!/bin/sh\necho $$ >"$4.pid"\nprintf +\n'
            + (
                "exec python3 -c 'import signal; signal.alarm(5); signal.pause()'\n"
                if wait
                else "cat response.tar\n"
            )
        )
        client.chmod(0o700)
        capture_profiles("test", self.folder, {"pods": {}}, 60, trigger)

    def test_all_probes_have_requested_a_capture_before_edits(self):
        start = []
        self.capture(lambda deadline: start.append(time.monotonic()))
        periods = json.loads(Path("profile-times.json").read_text())
        self.assertEqual(len(periods), len(NODES))
        self.assertLessEqual(max(row["acknowledged"] for row in periods.values()), start[0])
        self.assertEqual(Path("node-1-init/cpu.pprof").read_bytes(), b"x")

    def test_sigterm_reaps_every_client_before_cleanup(self):
        def stop(*_):
            raise SystemExit(1)

        old = signal.signal(signal.SIGTERM, stop)
        self.addCleanup(signal.signal, signal.SIGTERM, old)
        with self.assertRaises(SystemExit):
            self.capture(lambda deadline: signal.raise_signal(signal.SIGTERM), wait=True)
        pids = [int(path.read_text()) for path in Path.cwd().glob("*.pid")]
        self.assertEqual(len(pids), len(NODES))
        self.assertFalse(any(Path(f"/proc/{pid}").exists() for pid in pids))

    def test_edit_timestamps_use_the_capture_clock(self):
        response = b'{"metadata":{"annotations":{"key":"1"},"resourceVersion":"123"}}'
        with patch("lab.kubectl", return_value=response), patch("lab.time.sleep"):
            before = time.monotonic()
            edits(self.folder, "key", 10, 1)
        record = json.loads(Path("edits.jsonl").read_text())
        self.assertGreaterEqual(record["acknowledged"], before)


if __name__ == "__main__":
    unittest.main()
