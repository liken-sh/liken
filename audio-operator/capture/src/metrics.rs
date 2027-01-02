//! The metrics of the capture server.

use crate::failure::Reason;
use crate::request::Format;
use metricsport::{Kind, Scrape};
use std::collections::BTreeMap;
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::Duration;

/// The only value of the aspect label.
const AUDIO: (&str, &str) = ("aspect", "audio");

/// What the server counted since it started. A series begins with the first thing that it counts.
#[derive(Debug, Default)]
pub struct Metrics(Mutex<Counts>);

#[derive(Debug, Default)]
struct Counts {
    formats: BTreeMap<&'static str, Served>,
    failures: BTreeMap<&'static str, u64>,
    active: Option<u64>,
    /// By the key exchange group.
    handshakes: BTreeMap<&'static str, u64>,
    refused_handshakes: u64,
}

#[derive(Clone, Copy, Debug, Default)]
struct Served {
    bytes: u64,
    time: Duration,
}

/// The value of the reason label of a tap that failed.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Cause {
    /// The server can't read its leaf, so a handshake failed.
    Certificate,
    /// PipeWire didn't answer, or the encoder didn't start.
    Connect,
    /// The sound ended too early, in the encoder or in PipeWire.
    Encoder,
    /// The node has its limit of taps.
    Limit,
    /// PipeWire has no such node.
    Target,
    /// The stream has no link to the node.
    WrongTarget,
}

impl Cause {
    /// The cause of a failure, or nothing for a request that is wrong.
    pub fn of(reason: Reason) -> Option<Self> {
        match reason {
            Reason::NotFound | Reason::Invalid => None,
            Reason::NoSuchNode => Some(Cause::Target),
            Reason::Busy => Some(Cause::Limit),
            Reason::PipeWireUnavailable | Reason::EncoderFailed => Some(Cause::Connect),
            Reason::WrongTarget => Some(Cause::WrongTarget),
        }
    }

    fn name(self) -> &'static str {
        match self {
            Cause::Certificate => "certificate",
            Cause::Connect => "connect",
            Cause::Encoder => "encoder",
            Cause::Limit => "limit",
            Cause::Target => "target",
            Cause::WrongTarget => "wrong-target",
        }
    }
}

/// A tap that runs.
pub struct Active<'a>(&'a Metrics);

impl Drop for Active<'_> {
    fn drop(&mut self) {
        let mut counts = self.0.counts();
        counts.active = counts.active.map(|active| active - 1);
    }
}

impl Metrics {
    fn counts(&self) -> MutexGuard<'_, Counts> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Counts a tap that failed.
    pub fn failed(&self, cause: Cause) {
        *self.counts().failures.entry(cause.name()).or_default() += 1;
    }

    /// Makes the next tap panic where it is counted, because the number overflows.
    #[cfg(test)]
    pub fn overflow(&self) {
        self.counts().active = Some(u64::MAX);
    }

    /// Counts a tap as active until the result goes away.
    #[must_use]
    pub fn began(&self) -> Active<'_> {
        *self.counts().active.get_or_insert(0) += 1;
        Active(self)
    }

    /// Counts what the client of a tap got, at its end.
    pub fn ended(&self, format: Format, bytes: u64, time: Duration) {
        let mut counts = self.counts();
        let served = counts.formats.entry(format.name()).or_default();
        served.bytes += bytes;
        served.time += time;
    }

    /// Counts a handshake by its key exchange group, or one that failed.
    pub fn shook_hands(&self, group: Option<&'static str>) {
        let mut counts = self.counts();
        match group {
            Some(group) => *counts.handshakes.entry(group).or_default() += 1,
            None => counts.refused_handshakes += 1,
        }
    }

    /// Writes a scrape.
    pub fn scrape(&self, ready: bool, version: &str) -> String {
        use Kind::{Counter, Gauge};
        let counts = self.counts();
        let mut scrape = Scrape::default();
        if !counts.formats.is_empty() {
            let name = "audio_capture_bytes_total";
            let help = "Bytes this container has sent as capture bodies.";
            scrape.family(name, Counter, help);
            for (format, served) in &counts.formats {
                scrape.sample(name, &[AUDIO, ("format", format)], served.bytes as f64);
            }
        }
        if !counts.failures.is_empty() {
            let name = "audio_capture_failures_total";
            scrape.family(name, Counter, "Taps that failed, by the kind of failure.");
            for (reason, failures) in &counts.failures {
                scrape.sample(name, &[("reason", reason)], *failures as f64);
            }
        }
        scrape.single(
            "audio_capture_ready",
            Gauge,
            "One while the capture pod can read its leaf and can serve a tap.",
            f64::from(u8::from(ready)),
        );
        if !counts.formats.is_empty() {
            let name = "audio_capture_seconds_total";
            let help = "Seconds this container has held capture streams open.";
            scrape.family(name, Counter, help);
            for (format, served) in &counts.formats {
                let seconds = served.time.as_secs_f64();
                scrape.sample(name, &[AUDIO, ("format", format)], seconds);
            }
        }
        if let Some(active) = counts.active {
            let name = "audio_captures_active";
            scrape.family(name, Gauge, "Capture streams running on this node now.");
            scrape.sample(name, &[AUDIO], active as f64);
        }
        const LISTENER: (&str, &str) = ("listener", "capture");
        if counts.refused_handshakes > 0 {
            let name = "audio_tls_handshake_failures_total";
            let help = "TLS handshakes that did not complete, by listener.";
            scrape.family(name, Counter, help);
            scrape.sample(name, &[LISTENER], counts.refused_handshakes as f64);
        }
        if !counts.handshakes.is_empty() {
            let name = "audio_tls_handshakes_total";
            let help = "TLS handshakes that completed, by listener and by the negotiated key exchange group.";
            scrape.family(name, Counter, help);
            for (group, handshakes) in &counts.handshakes {
                scrape.sample(name, &[("group", group), LISTENER], *handshakes as f64);
            }
        }
        drop(counts);
        scrape.build("audio-capture", version);
        scrape.process();
        scrape.text()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    /// The numbers of the process are its own.
    fn without_numbers(scrape: &str) -> Vec<&str> {
        let each = scrape
            .lines()
            .map(|line| match line.starts_with("process_") {
                true => line.split(' ').next().unwrap_or_default(),
                false => line,
            });
        each.collect()
    }

    #[test]
    fn a_server_that_counted_everything_has_each_series_of_the_manual() {
        let metrics = Metrics::default();
        for format in [Format::Wav, Format::Flac, Format::Opus] {
            drop(metrics.began());
            metrics.ended(format, 0, Duration::ZERO);
        }
        for cause in [
            Cause::Certificate,
            Cause::Connect,
            Cause::Encoder,
            Cause::Limit,
            Cause::Target,
            Cause::WrongTarget,
        ] {
            metrics.failed(cause);
        }
        metrics.shook_hands(Some("X25519MLKEM768"));
        metrics.shook_hands(None);

        let scrape = metrics.scrape(true, "dev");

        let want = concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../testdata/capture/metrics.txt"
        );
        let want = fs::read_to_string(want).expect("reading the metrics");
        assert_eq!(without_numbers(&scrape), want.lines().collect::<Vec<_>>());
    }

    #[test]
    fn a_new_server_has_only_what_is_true_from_the_start() {
        let scrape = Metrics::default().scrape(false, "dev");
        let own: Vec<_> = scrape
            .lines()
            .filter(|line| !line.starts_with('#') && !line.starts_with("process_"))
            .collect();
        let build = r#"liken_build_info{component="audio-capture",version="dev"} 1"#;
        assert_eq!(own, ["audio_capture_ready 0", build]);
    }

    #[test]
    fn what_a_tap_sent_is_in_the_series_of_its_format() {
        let metrics = Metrics::default();
        let _running = metrics.began();
        drop(metrics.began());
        metrics.ended(Format::Opus, 700, Duration::from_millis(1500));
        let scrape = metrics.scrape(true, "dev");
        for series in [
            r#"audio_capture_bytes_total{aspect="audio",format="opus"} 700"#,
            r#"audio_capture_seconds_total{aspect="audio",format="opus"} 1.5"#,
            r#"audio_captures_active{aspect="audio"} 1"#,
        ] {
            assert!(
                scrape.lines().any(|line| line == series),
                "{series} is not in\n{scrape}"
            );
        }
    }
}
