//! The rows of a dataset, whose cells have a tab between them.

use std::borrow::Cow;
use std::io::{self, ErrorKind, Read};

/// The longest line has a few kilobytes, so a file with a line of this length is something else.
const LONGEST_LINE: usize = 1 << 20;
const BUFFER: usize = 64 * 1024;

/// One line of a file.
#[derive(Clone, Copy)]
pub struct Row<'a>(&'a [u8]);

impl<'a> Row<'a> {
    /// A cell by its column, and nothing for a cell without a value and for a row that is too short.
    pub fn cell(self, column: usize) -> &'a [u8] {
        let mut rest = self.0;
        for _ in 0..column {
            match memchr::memchr(b'\t', rest) {
                Some(tab) => rest = &rest[tab + 1..],
                None => return b"",
            }
        }
        let cell = &rest[..memchr::memchr(b'\t', rest).unwrap_or(rest.len())];
        // How IMDb writes that there is no value.
        if cell == br"\N" { b"" } else { cell }
    }

    pub fn text(self, column: usize) -> Cow<'a, str> {
        String::from_utf8_lossy(self.cell(column))
    }
}

/// Gives each line but the first, which has the names of the columns, to the caller.
pub(super) fn read(mut file: impl Read, keep: &mut dyn FnMut(Row<'_>)) -> io::Result<()> {
    let mut buffer = vec![0; BUFFER];
    // The bytes before `filled` are read, and have no newline before `searched`.
    let (mut filled, mut searched) = (0, 0);
    let mut heading = true;
    loop {
        if filled == buffer.len() {
            if filled == LONGEST_LINE {
                return Err(io::Error::other("a line is longer than one mebibyte"));
            }
            buffer.resize((filled * 2).min(LONGEST_LINE), 0);
        }
        let length = match file.read(&mut buffer[filled..]) {
            Ok(length) => length,
            Err(error) if error.kind() == ErrorKind::Interrupted => continue,
            Err(error) => return Err(error),
        };
        filled += length;
        let mut began = 0;
        for end in memchr::memchr_iter(b'\n', &buffer[searched..filled]) {
            let end = searched + end;
            if !std::mem::take(&mut heading) {
                keep(Row(without_returns(&buffer[began..end])));
            }
            began = end + 1;
        }
        if length == 0 {
            // The last line can be without a newline.
            if began < filled && !heading {
                keep(Row(without_returns(&buffer[began..filled])));
            }
            return Ok(());
        }
        buffer.copy_within(began..filled, 0);
        filled -= began;
        searched = filled;
    }
}

fn without_returns(mut line: &[u8]) -> &[u8] {
    while let Some(shorter) = line.strip_suffix(b"\r") {
        line = shorter;
    }
    line
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;

    #[derive(Deserialize)]
    struct Part {
        text: String,
        times: usize,
    }

    #[derive(Deserialize)]
    struct Recorded {
        parts: Option<Vec<Part>>,
        rows: Vec<Vec<String>>,
        failed: bool,
    }

    /// Gives a few bytes at each read.
    struct Slow<'a>(&'a [u8], usize);

    impl Read for Slow<'_> {
        fn read(&mut self, into: &mut [u8]) -> io::Result<usize> {
            let length = self.0.len().min(self.1).min(into.len());
            into[..length].copy_from_slice(&self.0[..length]);
            self.0 = &self.0[length..];
            Ok(length)
        }
    }

    fn cells_of(row: Row<'_>) -> Vec<String> {
        let columns = row.0.split(|byte| *byte == b'\t').count();
        assert_eq!(row.cell(columns), b"");
        let cells = (0..columns).map(|column| row.text(column).into_owned());
        cells
            .map(|cell| {
                if cell.len() > 100 {
                    format!("{} bytes", cell.len())
                } else {
                    cell
                }
            })
            .collect()
    }

    #[test]
    fn the_rows_are_those_that_were_recorded() {
        let recorded: Vec<Recorded> =
            serde_json::from_str(include_str!("../../../testdata/imdb/rows.json")).unwrap();
        for (at, one) in recorded.iter().enumerate() {
            let parts = one.parts.as_deref().unwrap_or_default();
            let text: String = parts
                .iter()
                .map(|part| part.text.repeat(part.times))
                .collect();
            for length in [1, 7, 4096, usize::MAX] {
                if text.len() > 100_000 && length < 100 {
                    continue;
                }
                let mut rows = Vec::new();
                let read = read(Slow(text.as_bytes(), length), &mut |row| {
                    if rows.len() < 20 {
                        rows.push(cells_of(row));
                    } else {
                        rows.truncate(19);
                        rows.push(vec!["and more".to_owned()]);
                    }
                });
                assert_eq!(read.is_err(), one.failed, "input {at}");
                if !one.failed {
                    assert_eq!(rows, one.rows, "input {at} by {length}");
                }
            }
        }
    }
}
