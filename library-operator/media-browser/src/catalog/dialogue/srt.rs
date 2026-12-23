// A SubRip file as the lines it holds. The files come from many hands, so
// the read takes what is there: any of the encodings they are found in,
// markup and override codes, blocks with no number or no blank line
// between them. A block it cannot read is left out, and the rest stands.

/// One line of dialogue: when it is said, and its text. A block of
/// several rows keeps its line breaks, because each row can be a different
/// person speaking.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Line {
    pub start_ms: i64,
    pub text: String,
}

/// The lines of one file, in the order they are said.
pub fn lines(bytes: &[u8]) -> Vec<Line> {
    let text = decoded(bytes).replace("\r\n", "\n").replace('\r', "\n");
    let mut found = Vec::new();
    let mut rows = text.split('\n').peekable();
    while let Some(row) = rows.next() {
        let Some(start_ms) = starts(row) else {
            continue;
        };
        let mut block: Vec<&str> = Vec::new();
        while let Some(row) = rows.next_if(|row| !row.trim().is_empty() && starts(row).is_none()) {
            block.push(row.trim());
        }
        // With no blank line between two blocks, the last row read is the
        // number of the next one.
        let next = rows.peek().is_some_and(|row| starts(row).is_some());
        if next && block.last().is_some_and(|row| numeral(row)) {
            block.pop();
        }
        let text = clean(&block.join("\n"));
        if !text.is_empty() {
            found.push(Line { start_ms, text });
        }
    }
    found.sort_by_key(|line| line.start_ms);
    found
}

fn numeral(row: &str) -> bool {
    !row.is_empty() && row.bytes().all(|byte| byte.is_ascii_digit())
}

// The start of a timing row, `00:57:17,320 --> 00:57:19,080`, in
// milliseconds, and nothing where the row is no timing.
fn starts(row: &str) -> Option<i64> {
    let (start, end) = row.split_once("-->")?;
    stamp(end.split_whitespace().next()?)?;
    stamp(start.trim())
}

fn stamp(text: &str) -> Option<i64> {
    let text = text.trim_start_matches('\u{feff}');
    let (clock, fraction) = text.split_once([',', '.']).unwrap_or((text, "0"));
    let mut parts = clock.split(':').map(str::trim);
    let (hours, minutes, seconds) = (parts.next()?, parts.next()?, parts.next()?);
    let number = |part: &str| part.parse::<i64>().ok().filter(|value| *value < 1_000);
    let whole = (number(hours)? * 60 + number(minutes)?) * 60 + number(seconds)?;
    let thousandths: String = format!("{fraction}000").chars().take(3).collect();
    Some(whole * 1_000 + number(&thousandths)?)
}

// The text of one block without its markup: `<i>` and `{\an8}`, the
// entities some writers escape, and what follows a zero byte, where every
// player stops.
fn clean(block: &str) -> String {
    let block = block.split('\0').next().unwrap_or_default();
    let mut text = String::with_capacity(block.len());
    let mut letters = block.chars().peekable();
    while let Some(letter) = letters.next() {
        let closes = match letter {
            '<' => Some('>'),
            '{' if letters.peek() == Some(&'\\') => Some('}'),
            _ => None,
        };
        match closes {
            // A mark with no end is text, such as "x < y".
            Some(end) if letters.clone().any(|letter| letter == end) => {
                letters.by_ref().find(|letter| *letter == end);
            }
            _ => text.push(letter),
        }
    }
    for (code, letter) in ENTITIES {
        if text.contains(code) {
            text = text.replace(code, letter);
        }
    }
    text.trim().to_string()
}

const ENTITIES: [(&str, &str); 10] = [
    ("\\h", " "),
    ("\\N", "\n"),
    ("\u{200e}", ""),
    ("&nbsp;", " "),
    ("&lt;", "<"),
    ("&gt;", ">"),
    ("&quot;", "\""),
    ("&#39;", "'"),
    ("&apos;", "'"),
    ("&amp;", "&"),
];

// The file's text. A byte order mark names UTF-16. Everything else is
// UTF-8 where it reads as that, and otherwise Windows-1252, the code page
// of the older files.
fn decoded(bytes: &[u8]) -> String {
    let wide = |pair: fn([u8; 2]) -> u16| {
        let units: Vec<u16> = bytes[2..]
            .as_chunks()
            .0
            .iter()
            .map(|two| pair(*two))
            .collect();
        String::from_utf16_lossy(&units)
    };
    match bytes {
        [0xff, 0xfe, ..] => wide(u16::from_le_bytes),
        [0xfe, 0xff, ..] => wide(u16::from_be_bytes),
        _ => match std::str::from_utf8(bytes) {
            Ok(text) => text.trim_start_matches('\u{feff}').to_string(),
            Err(_) => bytes.iter().map(|byte| western(*byte)).collect(),
        },
    }
}

// One byte of Windows-1252. It is Latin-1 but for the 32 places Latin-1
// gives to control codes.
fn western(byte: u8) -> char {
    const PLACES: [char; 32] = [
        '€', '\u{81}', '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', '\u{8d}', 'Ž',
        '\u{8f}', '\u{90}', '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', '\u{9d}',
        'ž', 'Ÿ',
    ];
    match byte {
        0x80..=0x9f => PLACES[usize::from(byte - 0x80)],
        _ => char::from(byte),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn read(text: &str) -> Vec<(i64, String)> {
        lines(text.as_bytes())
            .into_iter()
            .map(|line| (line.start_ms, line.text))
            .collect()
    }

    #[test]
    fn a_file_reads_as_its_lines_and_their_times() {
        let found = read(
            "\u{feff}1\r\n00:00:01,500 --> 00:00:03,000\r\nBring the lantern\r\ndown to the boat.\r\n\r\n\
             2\r\n01:02:03.4 --> 01:02:05.000 X1:10\r\n<i>And the</i> {\\an8}rope.\r\n",
        );
        assert_eq!(
            found,
            [
                (1_500, "Bring the lantern\ndown to the boat.".to_string()),
                (3_723_400, "And the rope.".to_string()),
            ]
        );
    }

    #[test]
    fn a_block_with_no_blank_line_before_the_next_keeps_its_own_rows() {
        let found =
            read("1\n00:00:01,000 --> 00:00:02,000\nOne.\n2\n00:00:03,000 --> 00:00:04,000\nTwo.");
        assert_eq!(found, [(1_000, "One.".into()), (3_000, "Two.".into())]);
    }

    #[test]
    fn a_damaged_block_is_left_out_and_the_rest_stands() {
        let found = read(
            "1\n00:00:xx,000 --> 00:00:02,000\nLost.\n\n2\n00:00:03,000 --> 00:00:04,000\n\n\
             3\n00:00:05,000 --> 00:00:06,000\nx < y &amp; z\0junk\n",
        );
        assert_eq!(found, [(5_000, "x < y & z".into())]);
        assert!(read("not a subtitle file at all").is_empty());
    }

    #[test]
    fn each_encoding_the_files_are_found_in_reads() {
        let text = "1\n00:00:01,000 --> 00:00:02,000\nCafé’s\n";
        let little: Vec<u8> = [0xff, 0xfe]
            .into_iter()
            .chain(text.encode_utf16().flat_map(u16::to_le_bytes))
            .collect();
        let big: Vec<u8> = [0xfe, 0xff]
            .into_iter()
            .chain(text.encode_utf16().flat_map(u16::to_be_bytes))
            .collect();
        let western = b"1\n00:00:01,000 --> 00:00:02,000\nCaf\xe9\x92s\n".to_vec();
        for bytes in [text.as_bytes().to_vec(), little, big, western] {
            assert_eq!(lines(&bytes)[0].text, "Café’s");
        }
    }
}
