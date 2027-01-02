//! mpv's JSON IPC socket, as its two clients in a playback pod use it: the
//! command sidecar and the display. mpv reads one command in each line, and
//! writes one reply or event in each line.
//!
//! mpv sends a `script-message` of one client to every client as a
//! `client-message`, so the two also talk to each other here. [`message`] has
//! the names of those messages.

use serde_json::{Value, json};

pub mod message;

/// mpv serves its socket on an `emptyDir` volume of the playback pod, because
/// the command sidecar and the display are other containers.
pub const SOCKET_PATH: &str = "/ipc/mpv.sock";

/// The `error` of a reply to a command that mpv ran. Any other value is mpv's
/// reason for refusing the command.
pub const SUCCESS: &str = "success";

/// The request id of a command whose reply nobody waits for.
const UNMATCHED_ID: u64 = 0;

/// A command for mpv: the command name followed by its arguments.
pub type Command = Vec<Value>;

/// One line that mpv wrote.
#[derive(Debug, Clone, PartialEq)]
pub enum Line {
    /// The reply to a command. `error` is [`SUCCESS`] when mpv ran the command.
    Reply { id: u64, data: Value, error: String },
    /// An observed property has a new value. mpv sends null for a property that
    /// has no value, such as the position before the first frame.
    Property { name: String, value: Value },
    /// A `script-message` arrived, with its arguments.
    Message(Vec<String>),
    /// mpv opened a file and selected its tracks.
    FileLoaded,
}

/// The line for a command whose reply is not matched to its sender.
pub fn line(command: &Command) -> String {
    self::command(UNMATCHED_ID, command.clone())
}

/// One command as a line of newline-delimited JSON. mpv copies `id` into the
/// reply as `request_id`.
pub fn command(id: u64, arguments: Command) -> String {
    format!("{}\n", json!({ "command": arguments, "request_id": id }))
}

/// The arguments of the command that makes mpv send a property now and on every
/// change. `id` is the number of the observation, which ends it.
pub fn observe(id: u64, name: &str) -> Command {
    vec![json!("observe_property"), json!(id), json!(name)]
}

pub fn get_property(name: &str) -> Command {
    vec![json!("get_property"), json!(name)]
}

/// Reads one line from mpv. It returns `None` for a line that is not JSON and
/// for an event that neither client uses.
pub fn decode(line: &str) -> Option<Line> {
    // Fields are moved out of the parsed value instead of cloned, because a
    // `track-list` has the whole list.
    let Value::Object(mut message) = serde_json::from_str::<Value>(line).ok()? else {
        return None;
    };
    let event = message.remove("event");
    match event.as_ref().and_then(Value::as_str) {
        Some("property-change") => {
            let Some(Value::String(name)) = message.remove("name") else {
                return None;
            };
            let value = message.remove("data").unwrap_or(Value::Null);
            Some(Line::Property { name, value })
        }
        Some("client-message") => {
            let Some(Value::Array(arguments)) = message.remove("args") else {
                return None;
            };
            let arguments = arguments
                .into_iter()
                .map(|argument| match argument {
                    Value::String(word) => word,
                    other => other.to_string(),
                })
                .collect();
            Some(Line::Message(arguments))
        }
        Some("file-loaded") => Some(Line::FileLoaded),
        Some(_) => None,
        None => {
            let id = message.get("request_id")?.as_u64()?;
            let data = message.remove("data").unwrap_or(Value::Null);
            let error = match message.remove("error") {
                Some(Value::String(error)) => error,
                _ => String::new(),
            };
            Some(Line::Reply { id, data, error })
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_command_is_one_line_of_json_carrying_its_request_id() {
        assert_eq!(
            command(7, get_property("time-pos")),
            "{\"command\":[\"get_property\",\"time-pos\"],\"request_id\":7}\n"
        );
        assert_eq!(
            line(&observe(3, "pause")),
            "{\"command\":[\"observe_property\",3,\"pause\"],\"request_id\":0}\n"
        );
    }

    #[test]
    fn a_property_change_reads_as_the_property_and_its_value() {
        assert_eq!(
            decode(r#"{"event":"property-change","id":2,"name":"time-pos","data":12.5}"#),
            Some(Line::Property {
                name: "time-pos".to_string(),
                value: json!(12.5),
            })
        );
        assert_eq!(
            decode(r#"{"event":"property-change","id":9,"name":"aid"}"#),
            Some(Line::Property {
                name: "aid".to_string(),
                value: Value::Null,
            })
        );
    }

    #[test]
    fn a_client_message_reads_as_its_words() {
        assert_eq!(
            decode(r#"{"event":"client-message","args":["summon"]}"#),
            Some(Line::Message(vec!["summon".to_string()]))
        );
        assert_eq!(
            decode(r#"{"event":"client-message","args":["liken-art","/art/a.bgra",760]}"#),
            Some(Line::Message(vec![
                "liken-art".to_string(),
                "/art/a.bgra".to_string(),
                "760".to_string(),
            ]))
        );
    }

    #[test]
    fn an_opened_file_reads_as_its_event() {
        assert_eq!(decode(r#"{"event":"file-loaded"}"#), Some(Line::FileLoaded));
    }

    #[test]
    fn a_reply_reads_as_its_request_id_and_its_datum() {
        assert_eq!(
            decode(r#"{"data":42.0,"request_id":1,"error":"success"}"#),
            Some(Line::Reply {
                id: 1,
                data: json!(42.0),
                error: SUCCESS.to_string(),
            })
        );
        assert_eq!(
            decode(r#"{"request_id":1}"#),
            Some(Line::Reply {
                id: 1,
                data: Value::Null,
                error: String::new(),
            })
        );
    }

    #[test]
    fn a_line_that_no_client_uses_decodes_as_none() {
        assert_eq!(decode("not json at all"), None);
        assert_eq!(decode("[1]"), None);
        assert_eq!(decode(r#"{"event":"seek"}"#), None);
        assert_eq!(decode(r#"{"event":"property-change","id":1}"#), None);
        assert_eq!(decode(r#"{"event":"client-message"}"#), None);
        assert_eq!(decode("{}"), None);
    }
}
