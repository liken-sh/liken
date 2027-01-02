//! What a process uses, with the names that Prometheus clients give it. Linux has each number in
//! /proc, and one that can't be read is left out.

use crate::scrape::{Kind, Scrape};
use rustix::param::{clock_ticks_per_second, page_size};
use rustix::process::{Resource, getrlimit};
use std::fs;

impl Scrape {
    /// Adds the processor time, the memory, the files, and the network traffic of this process.
    pub fn process(&mut self) {
        let stat = fs::read_to_string("/proc/self/stat").unwrap_or_default();
        let stat = Stat::read(&stat);
        let booted = fs::read_to_string("/proc/stat")
            .ok()
            .and_then(|text| booted(&text));
        let traffic = fs::read_to_string("/proc/self/net/netstat").ok();
        let traffic = traffic.and_then(|text| traffic_of(&text));
        let files = fs::read_dir("/proc/self/fd").map(|files| files.count());
        let ticks = clock_ticks_per_second() as f64;
        let limit = |resource| {
            getrlimit(resource)
                .current
                .map_or(u64::MAX as f64, |most| most as f64)
        };

        use Kind::{Counter, Gauge};
        if let Some(stat) = &stat {
            let help = "Total user and system CPU time spent in seconds.";
            self.single(
                "process_cpu_seconds_total",
                Counter,
                help,
                stat.ticks / ticks,
            );
        }
        let help = "Maximum number of open file descriptors.";
        self.single("process_max_fds", Gauge, help, limit(Resource::Nofile));
        if let Some((received, sent)) = traffic {
            let help = "Number of bytes received by the process over the network.";
            self.single(
                "process_network_receive_bytes_total",
                Counter,
                help,
                received,
            );
            let help = "Number of bytes sent by the process over the network.";
            self.single("process_network_transmit_bytes_total", Counter, help, sent);
        }
        if let Ok(files) = files {
            let help = "Number of open file descriptors.";
            self.single("process_open_fds", Gauge, help, files as f64);
        }
        if let Some(stat) = &stat {
            let help = "Resident memory size in bytes.";
            let resident = stat.resident_pages * page_size() as f64;
            self.single("process_resident_memory_bytes", Gauge, help, resident);
            if let Some(booted) = booted {
                let help = "Start time of the process since unix epoch in seconds.";
                let started = booted + stat.started / ticks;
                self.single("process_start_time_seconds", Gauge, help, started);
            }
            let help = "Virtual memory size in bytes.";
            self.single(
                "process_virtual_memory_bytes",
                Gauge,
                help,
                stat.virtual_bytes,
            );
        }
        let help = "Maximum amount of virtual memory available in bytes.";
        self.single(
            "process_virtual_memory_max_bytes",
            Gauge,
            help,
            limit(Resource::As),
        );
    }
}

/// The fields of /proc/self/stat that the metrics have. proc_pid_stat(5) numbers them from 1.
#[derive(Debug, PartialEq)]
struct Stat {
    ticks: f64,
    started: f64,
    virtual_bytes: f64,
    resident_pages: f64,
}

impl Stat {
    fn read(text: &str) -> Option<Self> {
        // The second field is the name of the program in brackets, and can have spaces.
        let (_, rest) = text.rsplit_once(')')?;
        let fields: Vec<&str> = rest.split_whitespace().collect();
        let field = |number: usize| fields.get(number - 3)?.parse::<f64>().ok();
        Some(Stat {
            ticks: field(14)? + field(15)?,
            started: field(22)?,
            virtual_bytes: field(23)?,
            resident_pages: field(24)?,
        })
    }
}

/// When the machine started, in seconds of Unix time.
fn booted(stat: &str) -> Option<f64> {
    stat.lines()
        .find_map(|line| line.strip_prefix("btime "))?
        .trim()
        .parse()
        .ok()
}

/// The bytes that the network of the pod received and sent. The kernel writes the names in one
/// line and the numbers in the next.
fn traffic_of(netstat: &str) -> Option<(f64, f64)> {
    let mut lines = netstat.lines().filter(|line| line.starts_with("IpExt:"));
    let (names, numbers) = (lines.next()?, lines.next()?);
    let of = |wanted: &str| {
        let position = names.split_whitespace().position(|name| name == wanted)?;
        numbers
            .split_whitespace()
            .nth(position)?
            .parse::<f64>()
            .ok()
    };
    Some((of("InOctets")?, of("OutOctets")?))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_fields_come_after_a_name_with_spaces() {
        let text = "7 (a ) name) S 1 7 7 0 -1 4194560 120 0 0 0 30 12 0 0 20 0 1 0 5000 9000000 250 18446744073709551615";
        let want = Stat {
            ticks: 42.0,
            started: 5000.0,
            virtual_bytes: 9e6,
            resident_pages: 250.0,
        };
        assert_eq!(Stat::read(text), Some(want));
        assert_eq!(Stat::read(""), None);
        assert_eq!(Stat::read("7 (name) S 1"), None);
    }

    #[test]
    fn the_start_of_the_machine_is_one_line_of_many() {
        assert_eq!(
            booted("cpu 1 2\nbtime 1795000000\nprocesses 9\n"),
            Some(1_795_000_000.0)
        );
        assert_eq!(booted("cpu 1 2\n"), None);
    }

    #[test]
    fn the_traffic_is_under_its_name() {
        let netstat =
            "TcpExt: A B\nTcpExt: 1 2\nIpExt: InPkts InOctets OutOctets\nIpExt: 3 400 500\n";
        assert_eq!(traffic_of(netstat), Some((400.0, 500.0)));
        assert_eq!(traffic_of("TcpExt: A\nTcpExt: 1\n"), None);
    }

    #[test]
    fn this_process_has_each_metric() {
        let mut scrape = Scrape::default();
        scrape.process();
        let text = scrape.text();
        let values = text.lines().filter(|line| !line.starts_with('#'));
        let names: Vec<&str> = values.filter_map(|line| line.split(' ').next()).collect();
        assert_eq!(
            names,
            [
                "process_cpu_seconds_total",
                "process_max_fds",
                "process_network_receive_bytes_total",
                "process_network_transmit_bytes_total",
                "process_open_fds",
                "process_resident_memory_bytes",
                "process_start_time_seconds",
                "process_virtual_memory_bytes",
                "process_virtual_memory_max_bytes",
            ]
        );
    }
}
