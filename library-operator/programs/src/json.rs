//! JSON in the one form that the columns of each catalog have. A walk writes the rows that differ, so
//! another text for the same value would be a write of almost every title.
//! The receivers of a webhook and the workers of a list get the same form. A text has no `<`, `>` or
//! `&`, so a page can have the document inside a script. A whole number has no point, also where the
//! catalog has it as a real number.

use std::io::{self, Write};

use serde::Serialize;
use serde_json::ser::{Formatter, Serializer};

struct Plain;

impl Formatter for Plain {
    fn write_string_fragment<W: ?Sized + Write>(
        &mut self,
        writer: &mut W,
        fragment: &str,
    ) -> io::Result<()> {
        let is_hidden = |c: char| matches!(c, '<' | '>' | '&' | '\u{2028}' | '\u{2029}');
        for part in fragment.split_inclusive(is_hidden) {
            match part.chars().next_back().filter(|c| is_hidden(*c)) {
                None => writer.write_all(part.as_bytes())?,
                Some(hidden) => {
                    writer.write_all(&part.as_bytes()[..part.len() - hidden.len_utf8()])?;
                    write!(writer, "\\u{:04x}", u32::from(hidden))?;
                }
            }
        }
        Ok(())
    }

    fn write_f64<W: ?Sized + Write>(&mut self, writer: &mut W, value: f64) -> io::Result<()> {
        let size = value.abs();
        if size == 0.0 || (1e-6..1e21).contains(&size) {
            return write!(writer, "{value}");
        }
        let text = format!("{value:e}");
        match text.split_once('e') {
            Some((digits, exponent)) if !exponent.starts_with('-') => {
                write!(writer, "{digits}e+{exponent}")
            }
            _ => writer.write_all(text.as_bytes()),
        }
    }
}

pub fn write(into: impl Write, value: &impl Serialize) -> io::Result<()> {
    Ok(value.serialize(&mut Serializer::with_formatter(into, Plain))?)
}

pub fn text(value: &impl Serialize) -> io::Result<Vec<u8>> {
    let mut text = Vec::new();
    write(&mut text, value)?;
    Ok(text)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_number_and_a_text_have_one_form() {
        let values = serde_json::json!([
            7.0,
            7.25,
            -0.0,
            1e-6,
            1e-7,
            1.5e-9,
            1e20,
            1e21,
            -2.5e22,
            9_007_199_254_740_993_i64,
            "<a> & \"b\"\n\u{1}\u{2028}é\u{2029}",
            "&",
            ""
        ]);
        assert_eq!(
            String::from_utf8(text(&values).unwrap()).unwrap(),
            "[7,7.25,-0,0.000001,1e-7,1.5e-9,100000000000000000000,1e+21,-2.5e+22,9007199254740993,\
             \"\\u003ca\\u003e \\u0026 \\\"b\\\"\\n\\u0001\\u2028é\\u2029\",\"\\u0026\",\"\"]"
        );
    }
}
