//! What the program reads in the messages of BlueZ and the bus. `testdata/bus-messages.json` has
//! the bytes of each message, and what the program reads in them.

use audio_daemons::bluez::{News, Profiles, profiles, rules, said};
use audio_daemons::registration::Found;
use serde::Deserialize;
use zbus::Message;

#[derive(Deserialize)]
struct Case {
    name: String,
    message: String,
    answer: Option<String>,
    adapters: Option<usize>,
    registered: Option<bool>,
    hosted: Option<usize>,
}

fn message(hex: &str) -> Message {
    let bytes = (0..hex.len())
        .step_by(2)
        .map(|at| u8::from_str_radix(&hex[at..at + 2], 16).unwrap())
        .collect();
    Message::from_parts(bytes, &mut Vec::new()).unwrap()
}

#[test]
fn each_message_says_what_the_go_program_read() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../testdata/bus-messages.json")).unwrap();
    assert!(cases.len() >= 33);
    for case in cases {
        let message = message(&case.message);
        if let Some(answer) = case.answer {
            let expected = match answer.as_str() {
                "changed" => Some(News::Changed),
                "owner" => Some(News::Owner),
                _ => None,
            };
            assert_eq!(said(&message), expected, "{}", case.name);
        } else {
            let found = Found {
                adapters: case.adapters.unwrap(),
                registered: case.registered.unwrap(),
            };
            let expected = Profiles {
                found,
                hosted: case.hosted.unwrap(),
            };
            assert_eq!(
                profiles(&message.body()).unwrap(),
                expected,
                "{}",
                case.name
            );
        }
    }
}

#[test]
fn the_rules_cover_the_owner_the_objects_and_both_interfaces() {
    let rules = rules().unwrap();
    for (rule, name) in rules.iter().zip([
        "NameOwnerChanged",
        "ObjectManager",
        "org.bluez.Adapter1",
        "org.bluez.Media1",
    ]) {
        assert!(rule.contains(name), "{rule}");
    }
    assert_eq!(rules.len(), 4);
}
