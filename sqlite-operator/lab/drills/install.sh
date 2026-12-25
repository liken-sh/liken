#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" install; fi
bash deploy.sh
setup
# The unprivileged writer on each node has committed through its CSI mount.
rollout

# The example of the manual, exactly as the page has it, in its own namespace.
page=../docs/content/docs/guides/add-a-database.md
awk '/^```yaml$/ {inside=1; print "---"; next} /^```$/ {inside=0} inside' "$page" > "$out/example.yaml"
kube delete namespace example --ignore-not-found --timeout=300s
kube apply -f "$out/example.yaml"
kube -n example rollout status deployment/visits --timeout=300s
kube -n example wait databases.sqlite.liken.sh/visits --for=condition=Ready --timeout=180s
# A larger transaction needs what one insert almost never does, such as a
# directory for the temporary files of SQLite.
kube -n example exec deployment/visits -- python -c '
import sqlite3, uuid
db = sqlite3.connect("/data/database.sqlite", timeout=10, isolation_level=None)
for _ in range(10):
    db.execute("BEGIN IMMEDIATE")
    db.executemany("INSERT INTO visits (id, node, at) VALUES (?, ?, ?)", [(str(uuid.uuid4()), "drill", 0) for _ in range(500)])
    db.execute("COMMIT")
count, = db.execute("SELECT count(*) FROM visits WHERE node = ?", ("drill",)).fetchone()
assert count == 5000, count
print("The example of the manual committed 5000 rows")
'
kube delete namespace example --timeout=300s
finish
