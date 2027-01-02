//! The end of what ffmpeg wrote to its stderr. It writes its version and its filters first, and
//! why it failed last.

/// How much of it an error can quote. A stream can run for hours, so the rest goes away.
const SIZE: usize = 4 << 10;

/// The last bytes of a stderr.
#[derive(Debug, Default)]
pub struct Tail(Vec<u8>);

impl Tail {
    /// Adds what came next.
    pub fn add(&mut self, bytes: &[u8]) {
        self.0.extend_from_slice(bytes);
        let over = self.0.len().saturating_sub(SIZE);
        self.0.drain(..over);
    }

    /// The last line that says why. A run that failed ends with lines that don't: the progress,
    /// the note that nothing was written, and "Conversion failed!". When there is no other line,
    /// it is the last one.
    pub fn cause(&self) -> String {
        let text = String::from_utf8_lossy(&self.0);
        let lines = || text.lines().map(str::trim).filter(|line| !line.is_empty());
        let cause = lines().rfind(|line| !is_epilogue(line));
        cause
            .or_else(|| lines().next_back())
            .unwrap_or("")
            .to_string()
    }
}

/// Whether a line is at the end of every run that failed. A component writes its name in front,
/// as in `[out#0/mp4] Nothing was written`.
fn is_epilogue(line: &str) -> bool {
    let line = match line
        .strip_prefix('[')
        .and_then(|line| line.split_once("] "))
    {
        Some((_, rest)) => rest,
        None => line,
    };
    line == "Conversion failed!"
        || line.starts_with("Nothing was written into output file")
        || line.starts_with("frame=")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn cause(written: &str) -> String {
        let mut tail = Tail::default();
        tail.add(written.as_bytes());
        tail.cause()
    }

    #[test]
    fn the_cause_is_the_last_line_that_says_one() {
        let nothing = "[out#0/mp4 @ 0x1] Nothing was written into output file, because at least one of its streams received no packets.";
        let config = "[Parsed_scale_vaapi_1 @ 0x1] Failed to create processing pipeline config: 12";
        for (written, want) in [
            (format!("{config}\n{nothing}\nConversion failed!\n"), config),
            (
                "device lost\nframe=    1 fps=0.0 q=0.0\n".to_string(),
                "device lost",
            ),
            (
                format!("{nothing}\nConversion failed!\n"),
                "Conversion failed!",
            ),
            (
                "Unrecognized option 'x'.".to_string(),
                "Unrecognized option 'x'.",
            ),
            ("\n \n".to_string(), ""),
        ] {
            assert_eq!(cause(&written), want);
        }
    }

    #[test]
    fn only_the_end_stays() {
        let mut tail = Tail::default();
        tail.add(b"the first line\n");
        tail.add(&[b'x'; SIZE]);
        tail.add(b"\nthe last line\n");
        assert_eq!(tail.0.len(), SIZE);
        assert_eq!(tail.cause(), "the last line");
    }
}
