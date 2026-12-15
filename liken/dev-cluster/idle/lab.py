"""The five machines defined by dev-cluster/cluster.yaml."""

import json
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor

NODES = [f"node-{i}" for i in range(1, 6)]
MACHINE = "liken-machine-operator"
CLUSTER = "liken-cluster-operator"
TARGET = "node-4"


def parallel(action, items):
    with ThreadPoolExecutor(max_workers=len(items)) as workers:
        return list(workers.map(action, items))


def kubectl(*args, stdin=None, timeout=30):
    return subprocess.run(
        ["./kubectl", *args],
        input=stdin,
        stdout=subprocess.PIPE,
        check=True,
        timeout=timeout,
    ).stdout


def get(*args):
    return json.loads(kubectl("get", *args, "-o", "json"))


def check(condition, message):
    if not condition:
        raise ValueError(message)


def lab():
    server = kubectl(
        "config", "view", "--minify", "-o", "jsonpath={.clusters[0].cluster.server}"
    ).decode()
    check(server == "https://127.0.0.1:16443", "expected the lab kubeconfig")
    cluster = get("cluster", "lab")
    spec = cluster["spec"]
    check(
        spec["leaders"] == NODES[:3]
        and spec["releases"]["source"] == "http://10.0.2.2:8017/releases",
        "expected the lab leaders and release source",
    )
    return cluster


def fleet(folder):
    cluster = lab()
    check(not cluster.get("status", {}).get("rebootTurns"), "reboot in progress")
    state = {
        "cluster": cluster["metadata"]["uid"],
        "runtime": cluster["spec"].get("runtime"),
        "features": cluster["spec"].get("features"),
        "nodes": {},
        "pods": {},
    }
    for item in get("nodes")["items"]:
        node = item["metadata"]["name"]
        status = item["status"]
        check(
            any(c["type"] == "Ready" and c["status"] == "True" for c in status["conditions"]),
            f"Node {node} is not Ready",
        )
        state["nodes"][node] = dict(capacity=status["capacity"], info=status["nodeInfo"])
    check(sorted(state["nodes"]) == NODES, "expected five lab Nodes")
    machines = get("machines")["items"]
    check(sorted(m["metadata"]["name"] for m in machines) == NODES, "expected five Machines")
    for item in machines:
        meta, status = item["metadata"], item["status"]
        node = meta["name"]
        check(
            status["phase"] == "Ready"
            and not status.get("pending")
            and status["observedGeneration"] == meta["generation"],
            f"{node} has pending work",
        )
        role = "leader" if node in cluster["spec"]["leaders"] else "follower"
        check(status.get("role") == role, f"{node} reports {status.get('role')}, expected {role}")
        state["nodes"][node].update(
            uid=meta["uid"],
            boot=status["boot"]["time"],
            version=status["version"]["liken"],
            role=status["role"],
            k3s=status.get("runtime", {}).get("k3s", {}),
        )
    check(len({n["version"] for n in state["nodes"].values()}) == 1, "mixed lab versions")
    lease = get("lease", CLUSTER, "-n", "liken-system")["spec"]
    state["election"] = [lease["holderIdentity"], lease.get("leaseTransitions")]
    apps = (MACHINE, CLUSTER, "machine-logs")
    images = {}
    for item in get(
        "pods", "-n", "liken-system", "-l", f"app.kubernetes.io/name in ({','.join(apps)})"
    )["items"]:
        meta, status = item["metadata"], item["status"]
        name = meta["name"]
        app = meta["labels"]["app.kubernetes.io/name"]
        containers = status["containerStatuses"]
        check(
            not meta.get("deletionTimestamp") and all(c["ready"] for c in containers),
            f"{name} is not stable",
        )
        ids = {c["name"]: c["imageID"] for c in containers}
        check(ids and all(ids.values()), f"{name} is missing container image IDs")
        check(
            images.setdefault(app, ids) == ids, f"{app} has different container image IDs on {name}"
        )
        if app == CLUSTER:
            check(lease["holderIdentity"].startswith(name + "_"), f"{name} is not elected")
        state["pods"][name] = dict(
            uid=meta["uid"],
            app=app,
            node=item["spec"]["nodeName"],
            containers={c["name"]: [c["imageID"], c["restartCount"]] for c in containers},
        )
    for app in apps:
        nodes = sorted(p["node"] for p in state["pods"].values() if p["app"] == app)
        check((len(nodes) == 1 if app == CLUSTER else nodes == NODES), f"missing {app}")
    (folder / "fleet.json").write_text(json.dumps(state, indent=2))
    return state


def probes(run, lifetime, profile):
    for node in NODES:
        # Reading /proc/PID/root across namespaces requires SYS_PTRACE.
        caps = {"drop": ["ALL"]}
        if profile:
            caps["add"] = ["SYS_PTRACE"]
        manifest = dict(
            apiVersion="v1",
            kind="Pod",
            metadata=dict(name=f"{run}-{node}", labels={"liken.sh/idle": run}),
            spec=dict(
                nodeName=node,
                hostPID=True,
                automountServiceAccountToken=False,
                tolerations=[{"operator": "Exists"}],
                restartPolicy="Never",
                activeDeadlineSeconds=lifetime,
                terminationGracePeriodSeconds=1,
                containers=[
                    dict(
                        name="observer",
                        image="busybox:1.38.0",
                        command=["sleep", str(lifetime)],
                        securityContext=dict(
                            allowPrivilegeEscalation=False,
                            readOnlyRootFilesystem=True,
                            capabilities=caps,
                        ),
                    )
                ],
            ),
        )
        kubectl("create", "-n", "default", "-f", "-", stdin=json.dumps(manifest).encode())
    kubectl(
        "wait",
        "-n",
        "default",
        "pods",
        "-l",
        f"liken.sh/idle={run}",
        "--for=condition=Ready",
        "--timeout=180s",
        timeout=190,
    )


def probe(run, node, *args):
    return ["exec", "-n", "default", f"{run}-{node}", "--", *args]


def observe(run, node, *args):
    return kubectl(*probe(run, node, *args))


def edits(folder, key, duration, count):
    start = time.monotonic()
    interval = duration / count
    with (folder / "edits.jsonl").open("x") as log:
        for index in range(count):
            time.sleep(max(0, start + index * interval - time.monotonic()))
            value = str(index + 1)
            reply = kubectl(
                "annotate", "--overwrite", "machine", TARGET, f"{key}={value}", "-o", "json"
            )
            meta = json.loads(reply)["metadata"]
            check(meta["annotations"][key] == value, "edit was not saved")
            acknowledged = time.monotonic()
            elapsed = acknowledged - start
            print(
                json.dumps(
                    dict(
                        after_seconds=elapsed,
                        acknowledged=acknowledged,
                        value=value,
                        resourceVersion=meta["resourceVersion"],
                    )
                ),
                file=log,
                flush=True,
            )
            check(elapsed < (index + 1) * interval, "edit missed deadline")
        time.sleep(max(0, start + duration - time.monotonic()))
