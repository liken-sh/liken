//! JSON as the Go program wrote it. A whole number has no point there, and a reader that wants
//! a whole number, such as the screen for a second of the history, refuses `3.0`.

use std::io::{self, Write};

use serde::Serialize;
use serde_json::Serializer;
use serde_json::ser::Formatter;

/// Below the first and from the second on, a number has an exponent.
const PLAIN: std::ops::Range<f64> = 1e-6..1e21;

struct Go;

impl Formatter for Go {
    fn write_f64<W: Write + ?Sized>(&mut self, writer: &mut W, value: f64) -> io::Result<()> {
        if value == 0.0 || PLAIN.contains(&value.abs()) {
            return write!(writer, "{value}");
        }
        let text = format!("{value:e}");
        match text.split_once("e-") {
            Some(_) => writer.write_all(text.as_bytes()),
            None => writer.write_all(text.replace('e', "e+").as_bytes()),
        }
    }
}

pub fn write(writer: impl Write, value: &impl Serialize) -> serde_json::Result<()> {
    value.serialize(&mut Serializer::with_formatter(writer, Go))
}

pub fn to_vec(value: &impl Serialize) -> serde_json::Result<Vec<u8>> {
    let mut text = Vec::new();
    write(&mut text, value)?;
    Ok(text)
}

pub fn to_string(value: &impl Serialize) -> serde_json::Result<String> {
    // The serializer writes only UTF-8.
    to_vec(value).map(|text| String::from_utf8_lossy(&text).into_owned())
}

/// What a reader gets, with the form of each number.
#[cfg(test)]
pub(crate) fn as_sent(value: impl Serialize) -> serde_json::Value {
    serde_json::from_str(&to_string(&value).unwrap()).unwrap()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn numbers_look_as_in_go() {
        let numbers = [
            0.0, -0.0, 1.0, 440.0, -12.5, 0.1, 1e-6, 1e-7, 2.5e-10, 1e16, 1e20, 1e21, 1.5e300,
        ];
        let want = "[0,-0,1,440,-12.5,0.1,0.000001,1e-7,2.5e-10,10000000000000000,\
                    100000000000000000000,1e+21,1.5e+300]";
        assert_eq!(to_string(&numbers).unwrap(), want);
        let value = serde_json::json!({"beatsPerMinute": 120.0, "bars": 4});
        let want = r#"{"bars":4,"beatsPerMinute":120}"#;
        assert_eq!(to_string(&value).unwrap(), want);
    }
}
