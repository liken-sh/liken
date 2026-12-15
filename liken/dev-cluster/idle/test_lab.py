import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from lab import CLUSTER, MACHINE, NODES, fleet


def resources():
    def pod(app, node):
        return dict(
            metadata=dict(name=app + node, uid=app + node, labels={"app.kubernetes.io/name": app}),
            spec=dict(nodeName=node),
            status=dict(
                containerStatuses=[dict(name="main", imageID=app, ready=True, restartCount=0)]
            ),
        )

    ready = dict(type="Ready", status="True")
    return {
        "cluster": dict(
            metadata=dict(uid="lab"),
            spec=dict(leaders=NODES[:3], releases=dict(source="http://10.0.2.2:8017/releases")),
        ),
        "nodes": dict(
            items=[
                dict(
                    metadata=dict(name=n), status=dict(conditions=[ready], capacity={}, nodeInfo={})
                )
                for n in NODES
            ]
        ),
        "machines": dict(
            items=[
                dict(
                    metadata=dict(uid=n, name=n, generation=1),
                    status=dict(
                        role="leader" if n in NODES[:3] else "follower",
                        phase="Ready",
                        observedGeneration=1,
                        boot=dict(time=1),
                        version=dict(liken="tree"),
                    ),
                )
                for n in NODES
            ]
        ),
        "lease": dict(spec=dict(holderIdentity=CLUSTER + "node-1_elected")),
        "pods": dict(
            items=[pod(app, n) for app in (MACHINE, "machine-logs") for n in NODES]
            + [pod(CLUSTER, "node-1")]
        ),
    }


def preflight(objects):
    def read(command, kind, *_):
        if command == "config":
            return b"https://127.0.0.1:16443"
        return json.dumps(objects[kind]).encode()

    with tempfile.TemporaryDirectory() as folder, patch("lab.kubectl", read):
        return fleet(Path(folder))


class Preflight(unittest.TestCase):
    def test_each_node_records_the_applied_memory_limit(self):
        objects = resources()
        applied = dict(goMemoryLimit="236Mi", goGC=50)
        objects["machines"]["items"][0]["status"]["runtime"] = dict(k3s=applied)
        self.assertEqual(preflight(objects)["nodes"]["node-1"]["k3s"], applied)

    def test_machine_still_running_as_follower(self):
        objects = resources()
        objects["machines"]["items"][0]["status"]["role"] = "follower"
        with self.assertRaisesRegex(ValueError, "node-1.*follower"):
            preflight(objects)

    def test_mixed_images_under_the_same_release(self):
        objects = resources()
        objects["pods"]["items"][0]["status"]["containerStatuses"][0]["imageID"] = "other"
        with self.assertRaisesRegex(ValueError, "liken-machine-operator.*image"):
            preflight(objects)

    def test_restart_counts_vary_by_node(self):
        objects = resources()
        objects["pods"]["items"][0]["status"]["containerStatuses"][0]["restartCount"] = 3
        self.assertEqual(preflight(objects)["nodes"]["node-4"]["role"], "follower")


if __name__ == "__main__":
    unittest.main()
