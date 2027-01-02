//! What MQTT allows in a topic and in a filter. A broker ends the session
//! over a packet that it does not allow. The client would send the same
//! packet again in the next session, so it refuses such a message when a
//! program gives it.

use crate::refused::Refused;

/// The longest topic together with its payload. Mosquitto's own limit for a
/// packet, `max_packet_size`, is 2,000,000 bytes by default.
pub const MAX_MESSAGE: usize = 1024 * 1024;

/// MQTT 3.1.1 section 1.5.3 gives the length of a string two bytes.
const MAX_TOPIC: usize = 65_535;

/// Whether a broker may end the session over this character in a topic. MQTT
/// 3.1.1 section 1.5.3 forbids U+0000, and lets a broker refuse the other
/// control characters and the code points that Unicode gives to no character.
/// Mosquitto refuses all of them.
fn ends_the_session(character: char) -> bool {
    let code = u32::from(character);
    character.is_control() || (0xfdd0..=0xfdef).contains(&code) || code & 0xfffe == 0xfffe
}

/// Checks a topic that the client publishes on or reads.
pub(crate) fn check(topic: &str, payload: usize) -> Result<(), Refused> {
    let allowed = !topic.is_empty()
        && topic.len() <= MAX_TOPIC
        && !topic.contains(['+', '#'])
        && !topic.contains(ends_the_session);
    if !allowed {
        return Err(Refused::Topic(topic.to_string()));
    }
    let bytes = topic.len() + payload;
    match bytes > MAX_MESSAGE {
        true => Err(Refused::TooLarge { bytes }),
        false => Ok(()),
    }
}

/// Checks a filter of a subscription.
pub(crate) fn check_filter(filter: &str) -> Result<(), Refused> {
    let allowed = rumqttc::valid_filter(filter)
        && filter.len() <= MAX_TOPIC
        && !filter.contains(ends_the_session);
    match allowed {
        true => Ok(()),
        false => Err(Refused::Topic(filter.to_string())),
    }
}

/// Whether a broker sends the messages of `topic` to a subscription to
/// `filter` (MQTT 3.1.1 section 4.7).
pub(crate) fn matches(topic: &str, filter: &str) -> bool {
    // A wildcard at the start matches no topic of the broker's own.
    if topic.starts_with('$') && !filter.starts_with('$') {
        return false;
    }
    let mut levels = topic.split('/');
    for wanted in filter.split('/') {
        // `a/#` also matches `a`, where no level is left.
        if wanted == "#" {
            return true;
        }
        match levels.next() {
            Some(level) if wanted == "+" || wanted == level => {}
            _ => return false,
        }
    }
    levels.next().is_none()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_topic_that_mqtt_does_not_allow_is_refused() {
        let long = "a".repeat(MAX_TOPIC + 1);
        for topic in ["", "a/+/b", "a/#", "a\0b", &long] {
            assert_eq!(check(topic, 0), Err(Refused::Topic(topic.into())));
        }
    }

    // A character at each end of every range that Mosquitto ends the session
    // over, in `mosquitto_validate_utf8`.
    const REFUSED: [char; 12] = [
        '\0',
        '\u{1}',
        '\n',
        '\u{1f}',
        '\u{7f}',
        '\u{80}',
        '\u{9f}',
        '\u{fdd0}',
        '\u{fdef}',
        '\u{fffe}',
        '\u{1ffff}',
        '\u{10ffff}',
    ];

    #[test]
    fn a_character_that_ends_the_session_is_refused_in_a_topic_and_in_a_filter() {
        for refused in REFUSED {
            let topic = format!("den/{refused}/status");

            assert_eq!(check(&topic, 0), Err(Refused::Topic(topic.clone())));
            assert_eq!(check_filter(&topic), Err(Refused::Topic(topic.clone())));
        }
    }

    // The characters beside those ranges, which a broker takes.
    #[test]
    fn a_character_that_a_broker_takes_is_allowed_in_a_topic_and_in_a_filter() {
        for allowed in [
            ' ',
            '~',
            '\u{a0}',
            'é',
            '\u{fdcf}',
            '\u{fdf0}',
            '\u{fffd}',
            '\u{10000}',
        ] {
            let topic = format!("den/{allowed}/status");

            assert_eq!(check(&topic, 0), Ok(()), "{topic:?}");
            assert_eq!(check_filter(&topic), Ok(()), "{topic:?}");
        }
    }

    #[test]
    fn a_message_is_refused_only_over_the_limit() {
        let topic = "den/status";

        assert_eq!(check(topic, MAX_MESSAGE - topic.len()), Ok(()));
        assert_eq!(
            check(topic, MAX_MESSAGE),
            Err(Refused::TooLarge {
                bytes: MAX_MESSAGE + topic.len()
            })
        );
    }

    #[test]
    fn a_filter_that_mqtt_does_not_allow_is_refused() {
        for filter in ["", "a/#/b", "a/b+", "a\0b"] {
            assert_eq!(check_filter(filter), Err(Refused::Topic(filter.into())));
        }
        assert_eq!(check_filter("a/+/b/#"), Ok(()));
    }

    #[test]
    fn a_filter_matches_as_a_broker_matches_it() {
        let cases = [
            ("den/tv/status", "den/tv/status", true),
            ("den/tv/status", "den/+/status", true),
            ("den/tv/status", "den/#", true),
            ("den", "den/#", true),
            ("den/tv", "den/+/status", false),
            ("den/tv/status", "den/tv", false),
            ("den/tv", "attic/#", false),
            ("$SYS/uptime", "#", false),
            ("$SYS/uptime", "$SYS/#", true),
        ];
        for (topic, filter, want) in cases {
            assert_eq!(matches(topic, filter), want, "{topic} against {filter}");
        }
    }
}
