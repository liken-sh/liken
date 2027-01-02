//! The text of a block in each form that a track has it in, as the plain lines that a person reads.
//! SubRip keeps its few tags, because a SubRip file has the same ones.

/// How a track has its text.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub enum Format {
    #[default]
    SubRip,
    SubStation,
    /// The timed text of 3GPP, and that of QuickTime.
    Timed,
}

impl Format {
    pub fn text(self, data: &[u8]) -> String {
        match self {
            Self::SubRip => tidy(before_zero(data)),
            Self::SubStation => tidy(&sub_station(before_zero(data))),
            Self::Timed => timed(data),
        }
    }
}

/// A text of the file, which a muxer can end with zero bytes.
pub fn terminated(data: &[u8]) -> String {
    before_zero(data)
        .utf8_chunks()
        .map(|chunk| chunk.valid())
        .collect()
}

/// The bytes before the first zero. Some muxers leave a zero and old bytes after the text of a
/// block, and FFmpeg stops at the zero too.
fn before_zero(data: &[u8]) -> &[u8] {
    data.split(|byte| *byte == 0).next().unwrap_or_default()
}

/// The lines of a text. An empty line would end a cue in a SubRip file, so there is none.
fn tidy(text: &[u8]) -> String {
    let text = readable(text);
    let mut lines = String::new();
    for line in text
        .split(['\n', '\r'])
        .map(str::trim)
        .filter(|line| !line.is_empty())
    {
        if !lines.is_empty() {
            lines.push('\n');
        }
        lines.push_str(line);
    }
    lines
}

/// The bytes as text, with one mark for each run of bytes that are none.
fn readable(text: &[u8]) -> String {
    let mut readable = String::with_capacity(text.len());
    let mut in_run = false;
    for chunk in text.utf8_chunks() {
        in_run &= chunk.valid().is_empty();
        readable.push_str(chunk.valid());
        if !chunk.invalid().is_empty() && !in_run {
            readable.push(char::REPLACEMENT_CHARACTER);
            in_run = true;
        }
    }
    readable
}

/// The fields before the text of an event in a Matroska block: the order, the layer, the style, the
/// name, three margins, and the effect.
const FIELDS: usize = 8;

/// The words of an event of Advanced SubStation. A block in braces is no words. One with `\p` and a
/// number above 0 makes the text after it the lines of a drawing, until another one ends it.
fn sub_station(event: &[u8]) -> Vec<u8> {
    let mut words = Vec::new();
    let mut drawing = false;
    let mut rest = event
        .splitn(FIELDS + 1, |byte| *byte == b',')
        .nth(FIELDS)
        .unwrap_or_default();
    while !rest.is_empty() {
        let (text, after) = cut(rest, b'{');
        if !drawing {
            words.extend_from_slice(text);
        }
        let Some(after) = after else { break };
        let (block, Some(next)) = cut(after, b'}') else {
            // A brace that nothing closes is text.
            if !drawing {
                words.push(b'{');
                words.extend_from_slice(after);
            }
            break;
        };
        drawing = drawing_after(block, drawing);
        rest = next;
    }
    with_spaces(&words)
}

fn cut(data: &[u8], at: u8) -> (&[u8], Option<&[u8]>) {
    match data.iter().position(|byte| *byte == at) {
        Some(place) => (&data[..place], Some(&data[place + 1..])),
        None => (data, None),
    }
}

/// The text with the line ends and the hard space of SubStation as what they stand for.
fn with_spaces(text: &[u8]) -> Vec<u8> {
    let mut made = Vec::with_capacity(text.len());
    let mut rest = text;
    while let Some((first, after)) = rest.split_first() {
        let sign = match (first, after.first()) {
            (b'\\', Some(b'N' | b'n')) => Some(b'\n'),
            (b'\\', Some(b'h')) => Some(b' '),
            _ => None,
        };
        made.push(sign.unwrap_or(*first));
        rest = &after[usize::from(sign.is_some())..];
    }
    made
}

/// Whether a drawing goes on after a block. `\p0` ends it, and another number starts it. `\pos` and
/// `\pbo` are other tags.
fn drawing_after(block: &[u8], drawing: bool) -> bool {
    let mut scales = block
        .split(|byte| *byte == b'\\')
        .filter_map(|tag| tag.strip_prefix(b"p"));
    let last = scales.rfind(|scale| scale.first().is_some_and(u8::is_ascii_digit));
    last.map_or(drawing, |scale| {
        scale.iter().any(|byte| !matches!(byte, b'0' | b' '))
    })
}

/// The text of a sample of timed text: two bytes of length, and then the text. Boxes of style can
/// follow. A text that starts with a byte order mark is UTF-16.
fn timed(sample: &[u8]) -> String {
    let Some((length, rest)) = sample.split_first_chunk::<2>() else {
        return String::new();
    };
    let text = &rest[..rest.len().min(u16::from_be_bytes(*length).into())];
    let units = |order: fn([u8; 2]) -> u16| {
        let units = text[2..].as_chunks::<2>().0.iter().map(|unit| order(*unit));
        let text: String = char::decode_utf16(units)
            .map(|letter| letter.unwrap_or(char::REPLACEMENT_CHARACTER))
            .collect();
        tidy(text.as_bytes())
    };
    match text {
        [0xFE, 0xFF, ..] => units(u16::from_be_bytes),
        [0xFF, 0xFE, ..] => units(u16::from_le_bytes),
        _ => tidy(before_zero(text)),
    }
}
