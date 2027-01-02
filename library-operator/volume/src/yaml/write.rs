//! Writes values as yaml.v3 writes them: with an indent of 4, lists indented
//! under their field, no line that is folded, and quotes only where a text would
//! be read as something else.

use std::cmp::Ordering;
use std::fmt::Write as _;

use super::scalar::{self, resolve};
use super::{Plain, Value::*};

/// A value, ready to be written.
#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Value {
    /// A number, a time, or another word that needs no quotes.
    Plain(String),
    Text(String),
    /// An id of a provider. One of only digits is a number, and any other has no
    /// quotes unless the syntax needs them.
    Id(String),
    List(Vec<Value>),
    Map(Vec<(String, Value)>),
    /// A map on one line, in braces.
    Flow(Vec<(String, Value)>),
}

/// The text of a whole file.
pub(crate) fn text_of(value: &Value) -> String {
    let mut text = Text::default();
    text.block(value, 0, At::Start);
    text.out
}

#[derive(Default)]
struct Text {
    out: String,
}

/// What is on the line already, before a value.
#[derive(Clone, Copy, PartialEq)]
enum At {
    Start,
    AfterName,
    AfterDash,
}

const INDENT: usize = 4;

impl Text {
    // Writes a value and the end of its line. `indent` is the column of the
    // fields or dashes around it.
    fn block(&mut self, value: &Value, indent: usize, at: At) {
        let inner = match at {
            At::Start => 0,
            At::AfterName => INDENT * (indent / INDENT + 1),
            At::AfterDash => indent + 2,
        };
        match value {
            List(list) if !list.is_empty() => {
                if at == At::AfterName {
                    self.out.push('\n');
                }
                for (place, item) in list.iter().enumerate() {
                    self.pad(inner, place == 0 && at == At::AfterDash);
                    self.out.push('-');
                    self.block(item, inner, At::AfterDash);
                }
            }
            Map(fields) if !fields.is_empty() => {
                match at {
                    At::AfterName => self.out.push('\n'),
                    At::AfterDash => self.out.push(' '),
                    At::Start => {}
                }
                for (place, (name, field)) in fields.iter().enumerate() {
                    self.pad(inner, place == 0 && at == At::AfterDash);
                    self.out.push_str(&on_one_line(name, false, true));
                    self.out.push(':');
                    self.block(field, inner, At::AfterName);
                }
            }
            _ => {
                if at != At::Start {
                    self.out.push(' ');
                }
                match value {
                    Text(text) if fits_a_block(text) => self.literal(text, inner),
                    _ => {
                        self.flow(value, false);
                        self.out.push('\n');
                    }
                }
            }
        }
    }

    fn pad(&mut self, columns: usize, already_there: bool) {
        if !already_there {
            self.out.extend(std::iter::repeat_n(' ', columns));
        }
    }

    fn flow(&mut self, value: &Value, inside: bool) {
        match value {
            Plain(word) => self.out.push_str(word),
            Text(text) => self.out.push_str(&on_one_line(text, inside, false)),
            Id(id) => self.out.push_str(&id_text(id, inside)),
            List(list) => {
                self.out.push('[');
                for (place, item) in list.iter().enumerate() {
                    self.comma(place);
                    self.flow(item, true);
                }
                self.out.push(']');
            }
            Map(fields) | Flow(fields) => {
                self.out.push('{');
                for (place, (name, field)) in fields.iter().enumerate() {
                    self.comma(place);
                    self.out.push_str(&on_one_line(name, true, true));
                    self.out.push_str(": ");
                    self.flow(field, true);
                }
                self.out.push('}');
            }
        }
    }

    fn comma(&mut self, place: usize) {
        if place > 0 {
            self.out.push_str(", ");
        }
    }

    // A text with several lines, each on a line of its own.
    fn literal(&mut self, text: &str, indent: usize) {
        self.out.push('|');
        if !text.ends_with('\n') {
            self.out.push('-');
        } else if text == "\n" || text.ends_with("\n\n") {
            self.out.push('+');
        }
        self.out.push('\n');
        for line in text.strip_suffix('\n').unwrap_or(text).split('\n') {
            if !line.is_empty() {
                self.pad(indent, false);
                self.out.push_str(line);
            }
            self.out.push('\n');
        }
    }
}

// Whether a text goes on lines of its own. A text that starts with a space or an
// empty line needs a number there that says how far it is indented. yaml.v3
// writes a wrong one in most places, so such a text goes in quotes.
fn fits_a_block(text: &str) -> bool {
    text.contains('\n')
        && !text.starts_with([' ', '\n'])
        && !text.ends_with(' ')
        && !text.contains(" \n")
        && !text.chars().any(|c| is_special(c) || is_rare_break(c))
}

fn on_one_line(text: &str, in_flow: bool, is_name: bool) -> String {
    let needs_quotes = resolve(text) != Plain::Text || scalar::is_old_value(text);
    if needs_quotes || text.contains('\n') {
        return double_quoted(text);
    }
    quoted_if_needed(text, in_flow, is_name)
}

// An id of only digits is a number, as the providers write it. One that a reader
// would change, such as `007`, is a text in quotes.
fn id_text(id: &str, in_flow: bool) -> String {
    let digits = !id.is_empty() && id.bytes().all(|byte| byte.is_ascii_digit());
    let same = match resolve(id) {
        Plain::Int(value) => value.to_string() == id,
        Plain::Large(value) => value.to_string() == id,
        _ => false,
    };
    if id.contains('\n') || digits && !same {
        return double_quoted(id);
    }
    quoted_if_needed(id, in_flow, false)
}

fn quoted_if_needed(text: &str, in_flow: bool, is_name: bool) -> String {
    let shape = Shape::of(text);
    let plain = if in_flow {
        shape.plain_in_flow && !text.is_empty()
    } else {
        shape.plain && !(is_name && text.is_empty())
    };
    if plain {
        text.to_owned()
    } else if shape.single_quotes {
        format!("'{}'", text.replace('\'', "''"))
    } else {
        double_quoted(text)
    }
}

// How a text on one line can be written.
struct Shape {
    plain: bool,
    plain_in_flow: bool,
    single_quotes: bool,
}

impl Shape {
    fn of(text: &str) -> Self {
        let mut plain = !text.starts_with("---") && !text.starts_with("...");
        let mut plain_in_flow = plain;
        let mut after_space = true;
        let mut chars = text.chars().peekable();
        let mut first = true;
        while let Some(c) = chars.next() {
            let before_space = chars.peek().is_none_or(|next| matches!(next, ' ' | '\t'));
            let (breaks, breaks_flow) = match c {
                '#' | ',' | '[' | ']' | '{' | '}' | '&' | '*' | '!' | '|' | '>' | '\'' | '"'
                | '%' | '@' | '`'
                    if first =>
                {
                    (true, true)
                }
                '?' | ':' if first => (before_space, true),
                '-' if first => (before_space, before_space),
                ',' | '?' | '[' | ']' | '{' | '}' => (false, true),
                ':' => (before_space, true),
                '#' => (after_space, after_space),
                _ => (false, false),
            };
            plain &= !breaks;
            plain_in_flow &= !breaks_flow;
            after_space = matches!(c, ' ' | '\t' | '\0' | '\r' | '\u{85}');
            first = false;
        }
        let special = text
            .chars()
            .any(|c| c == '\t' || is_special(c) || is_rare_break(c));
        let spaces_around = text.starts_with(' ') || text.ends_with(' ');
        Self {
            plain: plain && !special && !spaces_around,
            plain_in_flow: plain_in_flow && !special && !spaces_around,
            single_quotes: !special,
        }
    }
}

// The characters that are written as an escape. An emoji is one of them.
fn is_special(c: char) -> bool {
    !matches!(c, '\t' | '\n' | ' '..='~' | '\u{a0}'..='\u{fffd}') || c == '\u{feff}'
}

// Two characters that end a line for YAML 1.1 and that YAML 1.2 reads as text.
fn is_rare_break(c: char) -> bool {
    matches!(c, '\u{2028}' | '\u{2029}')
}

// yaml.v3 escapes every character of a text that starts with a byte order mark.
fn double_quoted(text: &str) -> String {
    let escapes_all = text.starts_with('\u{feff}');
    let mut out = String::with_capacity(text.len() + 2);
    out.push('"');
    for c in text.chars() {
        let escape = match c {
            '\0' => "\\0",
            '\u{7}' => "\\a",
            '\u{8}' => "\\b",
            '\t' => "\\t",
            '\n' => "\\n",
            '\u{b}' => "\\v",
            '\u{c}' => "\\f",
            '\r' => "\\r",
            '\u{1b}' => "\\e",
            '"' => "\\\"",
            '\\' => "\\\\",
            '\u{85}' => "\\N",
            '\u{2028}' => "\\L",
            '\u{2029}' => "\\P",
            _ if !is_special(c) && !escapes_all => {
                out.push(c);
                continue;
            }
            _ => "",
        };
        out.push_str(escape);
        if escape.is_empty() {
            let code = u32::from(c);
            // Writing to a text can't fail.
            let _ = match code {
                0..=0xff => write!(out, "\\x{code:02X}"),
                0x100..=0xffff => write!(out, "\\u{code:04X}"),
                _ => write!(out, "\\U{code:08X}"),
            };
        }
    }
    out.push('"');
    out
}

/// The order of the names in a map that has no order of its own: letters after
/// other characters, and a number in a name by its value.
pub(super) fn name_order(a: &str, b: &str) -> Ordering {
    let (a, b): (Vec<char>, Vec<char>) = (a.chars().collect(), b.chars().collect());
    let Some(at) = a.iter().zip(&b).position(|(a, b)| a != b) else {
        return a.len().cmp(&b.len());
    };
    let (mine, other) = (a[at], b[at]);
    let after_digit = at > 0 && a[at - 1].is_ascii_digit();
    match (mine.is_alphabetic(), other.is_alphabetic()) {
        (true, true) => return mine.cmp(&other),
        (true, false) if after_digit => return Ordering::Less,
        (true, false) => return Ordering::Greater,
        (false, true) if after_digit => return Ordering::Greater,
        (false, true) => return Ordering::Less,
        (false, false) => {}
    }
    // A zero after the start of a number is a digit of it, and not a zero in
    // front of one.
    let in_number = (mine == '0' || other == '0')
        && a[..at]
            .iter()
            .rev()
            .take_while(|c| c.is_ascii_digit())
            .any(|c| *c != '0');
    let number = |text: &[char]| {
        let digits = text[at..].iter().map_while(|c| c.to_digit(10));
        digits.fold((u64::from(in_number), 0), |(value, count), digit| {
            (value.wrapping_mul(10).wrapping_add(digit.into()), count + 1)
        })
    };
    number(&a).cmp(&number(&b)).then(mine.cmp(&other))
}
