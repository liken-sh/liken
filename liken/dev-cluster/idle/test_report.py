import unittest

from report import guest, metrics, compare, component, differences


def stat(pid, name, start, ticks):
    return f"{pid} ({name}) S 0 0 0 0 0 0 0 0 0 0 {ticks} 0 0 0 0 0 1 0 {start} 0 512"


def snapshot(seconds, ticks, switches, child_start=30, steal=0):
    return f"""boot abc
uptime {seconds}
cpu {ticks} 0 10 3000 50 0 0 {steal} 80 0
ctxt {switches}
disk vda 1 {ticks}
p - - {stat(1, "init", 1, 5)}
p 5 {ticks} {ticks * 512} {ticks * 3} {ticks // 4} {ticks // 8} {stat(2, "k3s ) server", 20, ticks // 2)}
t 2 {switches} 4 {stat(2, "thread", 20, 0)}
t 2 {switches} 7 {stat(4, "thread", child_start, 0)}
p - - {stat(3, "liken-machine-o", child_start, ticks)}
end
"""


class Guest(unittest.TestCase):
    def test_only_survivors_count_towards_process_cpu(self):
        interval = guest(snapshot(50, 100, 12), snapshot(60, 140, 17, 31))
        self.assertEqual(interval["millicores"], 40)
        self.assertEqual(interval["unattributed_millicores"], 20)
        self.assertEqual(interval["exited"], 1)
        self.assertEqual(interval["started"], 1)
        self.assertEqual(interval["write_bytes"], 40 * 512)
        self.assertIsNone(interval["processes"][0]["read_bytes"])
        k3s = interval["processes"][1]
        self.assertEqual(k3s["name"], "k3s ) server")
        self.assertEqual(k3s["millicores"], 20)
        self.assertEqual(k3s["voluntary"], 5)
        self.assertEqual(k3s["matched_threads"], 1)
        self.assertEqual(k3s["rss_kib"], 2048)

    def test_read_calls_include_reads_that_never_reach_storage(self):
        result = guest(snapshot(10, 100, 12), snapshot(20, 140, 17))
        process = result["processes"][1]
        self.assertEqual(process["read_bytes"], 0)
        self.assertEqual(process["rchar"], 20480)
        self.assertEqual(process["wchar"], 120)
        self.assertEqual(process["syscr"], 10)
        self.assertEqual(process["syscw"], 5)
        self.assertIsNone(result["processes"][0]["syscr"])

    def test_stolen_time_is_separate_from_guest_cpu(self):
        interval = guest(snapshot(10, 100, 12, steal=100), snapshot(20, 140, 17, steal=850))
        self.assertEqual(interval["steal_millicores"], 750)
        self.assertEqual(interval["millicores"], 40)

    def test_operator_names(self):
        self.assertEqual(component(1, "liken"), "init")
        self.assertEqual(component(2, "liken-cluster-o"), "liken-cluster-operator")
        self.assertEqual(component(3, "liken-machine-o"), "liken-machine-operator")
        self.assertEqual(component(4, "containerd-shim"), "containerd-shim")

    def test_truncated_output(self):
        with self.assertRaisesRegex(ValueError, "incomplete"):
            guest(snapshot(50, 100, 12), snapshot(60, 140, 17)[:-4])

    def test_reboot(self):
        with self.assertRaisesRegex(ValueError, "reboot"):
            guest(snapshot(50, 100, 12), snapshot(60, 140, 17).replace("abc", "def"))


def scrape(cpu, start=1):
    return f"""# TYPE process_cpu_seconds_total counter
process_start_time_seconds {start}
process_cpu_seconds_total {cpu}
go_goroutines 5
liken_reconcile_duration_seconds_count{{kind="Machine"}} 100
"""


class Operators(unittest.TestCase):
    def test_new_counter(self):
        series = 'liken_machine_passes_total{cause="machine event"}'
        report = metrics(scrape(1), scrape(1.5) + series + " 10\n", 5)
        self.assertEqual(report["millicores"], 100)
        self.assertEqual(report["deltas"][series], 10)

    def test_restart(self):
        with self.assertRaisesRegex(ValueError, "restarted"):
            metrics(scrape(1), scrape(1.5, 2), 10)

    def test_missing_cluster_watch_passes_cannot_confirm_edits(self):
        operators = dict(
            cluster=dict(
                app="liken-cluster-operator", node="node-1", deltas={}, seconds=5, millicores=2
            ),
            machine=dict(
                app="liken-machine-operator", node="node-4", deltas={}, seconds=5, millicores=1
            ),
        )
        window = dict(nodes={}, operators=operators)
        self.assertEqual(differences(window, window, 1)["cluster_watch_passes"], 0)

    def test_missing_counter(self):
        with self.assertRaisesRegex(ValueError, "disappeared"):
            metrics(scrape(1) + 'liken_work_total{domain="flux"} 3\n', scrape(2), 10)

    def test_control_cost_uses_actual_duration(self):
        self.assertAlmostEqual(compare(10, 15, 12, 3), 0.02)


if __name__ == "__main__":
    unittest.main()
