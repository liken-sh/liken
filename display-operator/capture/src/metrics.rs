//! The metrics of the capture server.

use crate::conversion::Graph;
use crate::failure::Reason;
use crate::request::Format;
use metricsport::{Kind, Scrape};
use std::collections::BTreeMap;
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::Duration;

/// The only value of the aspect label.
const SCREEN: (&str, &str) = ("aspect", "screen");

/// What the server counted since it started.
#[derive(Debug, Default)]
pub struct Metrics(Mutex<Counts>);

#[derive(Debug, Default)]
struct Counts {
    formats: [Served; Format::ALL.len()],
    failures: [u64; Cause::ALL.len()],
    active: u64,
    /// By the key exchange group.
    handshakes: BTreeMap<&'static str, u64>,
    refused_handshakes: u64,
}

#[derive(Clone, Copy, Debug, Default)]
struct Served {
    bytes: u64,
    time: Duration,
    frames: u64,
}

/// The value of the reason label of a capture that failed.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Cause {
    /// The output has its limit of captures.
    Busy,
    /// The compositor is away, or went away.
    Compositor,
    /// The compositor refused.
    Denied,
    /// ffmpeg failed.
    Encoder,
}

impl Cause {
    const ALL: [Cause; 4] = [
        Cause::Busy,
        Cause::Compositor,
        Cause::Denied,
        Cause::Encoder,
    ];

    /// The cause of a failure, or nothing for a request that is wrong.
    pub fn of(reason: Reason) -> Option<Self> {
        match reason {
            Reason::NotFound | Reason::Invalid => None,
            Reason::Busy => Some(Cause::Busy),
            Reason::CompositorUnavailable => Some(Cause::Compositor),
            Reason::CaptureDenied => Some(Cause::Denied),
            Reason::EncoderFailed => Some(Cause::Encoder),
        }
    }

    fn name(self) -> &'static str {
        match self {
            Cause::Busy => "busy",
            Cause::Compositor => "compositor",
            Cause::Denied => "denied",
            Cause::Encoder => "encoder",
        }
    }
}

/// A capture that runs.
pub struct Active<'a>(&'a Metrics);

impl Drop for Active<'_> {
    fn drop(&mut self) {
        self.0.counts().active -= 1;
    }
}

impl Metrics {
    fn counts(&self) -> MutexGuard<'_, Counts> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Counts a frame of the compositor.
    pub fn framed(&self, format: Format) {
        self.counts().formats[format as usize].frames += 1;
    }

    /// Counts a capture that failed.
    pub fn failed(&self, cause: Cause) {
        self.counts().failures[cause as usize] += 1;
    }

    /// Makes the next capture panic where it is counted, because the number overflows.
    #[cfg(test)]
    pub fn overflow(&self) {
        self.counts().active = u64::MAX;
    }

    /// Makes the next frame of a format panic where it is counted.
    #[cfg(test)]
    pub fn overflow_frames(&self, format: Format) {
        self.counts().formats[format as usize].frames = u64::MAX;
    }

    /// Counts a capture as active until the result goes away.
    #[must_use]
    pub fn began(&self) -> Active<'_> {
        self.counts().active += 1;
        Active(self)
    }

    /// Counts what the client of a capture got, at its end.
    pub fn ended(&self, format: Format, bytes: u64, time: Duration) {
        let mut counts = self.counts();
        let served = &mut counts.formats[format as usize];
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

    /// Writes a scrape. Each series is there from the start, because a rate can't count the first
    /// failure when the series begins with it.
    pub fn scrape(&self, ready: bool, graph: Option<Graph>, version: &str) -> String {
        use Kind::{Counter, Gauge};
        let counts = self.counts();
        let mut scrape = Scrape::default();
        // Sorted by the media type, as a registry of Prometheus writes them.
        let mut formats = Format::ALL;
        formats.sort_by_key(|format| format.media_type());
        let by_format =
            formats.map(|format| (format.media_type(), counts.formats[format as usize]));

        let name = "display_capture_bytes_total";
        scrape.family(
            name,
            Counter,
            "Bytes this capture server encoded and sent, by aspect and format.",
        );
        for (format, served) in &by_format {
            scrape.sample(name, &[SCREEN, ("format", format)], served.bytes as f64);
        }
        let name = "display_capture_conversion";
        scrape.family(
            name,
            Gauge,
            "1 on the graph this node converts frames with, 0 on the other.",
        );
        for each in [Graph::Software, Graph::Vaapi] {
            let value = f64::from(u8::from(graph == Some(each)));
            scrape.sample(name, &[("graph", each.name())], value);
        }
        let name = "display_capture_failures_total";
        scrape.family(name, Counter, "Captures that failed, by reason.");
        for cause in Cause::ALL {
            let failures = counts.failures[cause as usize];
            scrape.sample(name, &[("reason", cause.name())], failures as f64);
        }
        let name = "display_capture_frames_total";
        scrape.family(
            name,
            Counter,
            "Frames this capture server received from the compositor, by format.",
        );
        for (format, served) in &by_format {
            scrape.sample(name, &[("format", format)], served.frames as f64);
        }
        scrape.single(
            "display_capture_ready",
            Gauge,
            "1 while the capture server can read the leaf that the kubelet wrote for it, 0 while it cannot.",
            f64::from(u8::from(ready)),
        );
        let name = "display_capture_seconds_total";
        scrape.family(
            name,
            Counter,
            "Seconds this capture server spent streaming, by aspect and format.",
        );
        for (format, served) in &by_format {
            scrape.sample(
                name,
                &[SCREEN, ("format", format)],
                served.time.as_secs_f64(),
            );
        }
        let name = "display_captures_active";
        scrape.family(name, Gauge, "Captures running on this node right now.");
        scrape.sample(name, &[SCREEN], counts.active as f64);

        const LISTENER: (&str, &str) = ("listener", "capture");
        let name = "display_tls_handshake_failures_total";
        scrape.family(name, Counter, "TLS handshakes that failed, by listener.");
        scrape.sample(name, &[LISTENER], counts.refused_handshakes as f64);
        if !counts.handshakes.is_empty() {
            let name = "display_tls_handshakes_total";
            let help = "TLS handshakes that completed, by listener and by the key exchange group they negotiated.";
            scrape.family(name, Counter, help);
            for (group, handshakes) in &counts.handshakes {
                scrape.sample(name, &[("group", group), LISTENER], *handshakes as f64);
            }
        }
        drop(counts);
        scrape.build("display-capture", version);
        scrape.process();
        scrape.text()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn a_new_server_has_each_series_of_the_manual() {
        let scrape = Metrics::default().scrape(true, Some(Graph::Software), "dev");
        // The numbers of the process are its own.
        let without_numbers = scrape
            .lines()
            .map(|line| match line.starts_with("process_") {
                true => line.split(' ').next().unwrap_or_default(),
                false => line,
            });
        let want = concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../testdata/capture/metrics.txt"
        );
        let want = fs::read_to_string(want).expect("reading the metrics");
        assert_eq!(
            without_numbers.collect::<Vec<_>>(),
            want.lines().collect::<Vec<_>>()
        );
    }

    #[test]
    fn what_happened_is_in_the_series() {
        let metrics = Metrics::default();
        let _running = metrics.began();
        drop(metrics.began());
        metrics.framed(Format::Mp4);
        metrics.ended(Format::Mp4, 700, Duration::from_millis(1500));
        metrics.failed(Cause::Encoder);
        metrics.shook_hands(Some("X25519MLKEM768"));
        metrics.shook_hands(None);
        let scrape = metrics.scrape(false, None, "dev");
        for series in [
            r#"display_capture_bytes_total{aspect="screen",format="video/mp4"} 700"#,
            r#"display_capture_seconds_total{aspect="screen",format="video/mp4"} 1.5"#,
            r#"display_capture_frames_total{format="video/mp4"} 1"#,
            r#"display_capture_failures_total{reason="encoder"} 1"#,
            r#"display_captures_active{aspect="screen"} 1"#,
            r#"display_capture_conversion{graph="vaapi"} 0"#,
            "display_capture_ready 0",
            r#"display_tls_handshakes_total{group="X25519MLKEM768",listener="capture"} 1"#,
            r#"display_tls_handshake_failures_total{listener="capture"} 1"#,
        ] {
            assert!(
                scrape.lines().any(|line| line == series),
                "{series} is not in\n{scrape}"
            );
        }
    }
}
