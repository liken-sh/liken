//! The topics of the message bus that the sidecars build themselves. The operator
//! passes the others in the environment.

/// The topic under which every topic of media-operator is, when `MEDIA_TOPIC_BASE` has
/// none.
pub const DEFAULT_BASE: &str = "liken/media";

/// The topics of one `Play`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Play {
    pub status: String,
    pub availability: String,
    pub commands: String,
}

pub fn play(base: &str, namespace: &str, name: &str) -> Play {
    let topic = |kind: &str| format!("{base}/plays/{namespace}/{name}/{kind}");
    Play {
        status: topic("status"),
        availability: topic("availability"),
        commands: topic("commands"),
    }
}

/// The topics of one `Remote`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Remote {
    /// The keys that somebody presses, repeats, and lets go.
    pub events: String,
    pub availability: String,
    /// The codes that the controller has.
    pub codes: String,
    /// The key table, which the operator publishes.
    pub keys: String,
}

pub fn remote(base: &str, namespace: &str, name: &str) -> Remote {
    let topic = |kind: &str| format!("{base}/remotes/{namespace}/{name}/{kind}");
    Remote {
        events: topic("events"),
        availability: topic("availability"),
        codes: topic("codes"),
        keys: topic("keys"),
    }
}

/// Where a playback pod publishes what follows the run, such as `home`.
pub fn player_commands(base: &str, namespace: &str, name: &str) -> String {
    format!("{base}/players/{namespace}/{name}/commands")
}

/// The topic that asks the operator to move a remote's focus to the next `Player`.
pub fn focus_cycle(focus: &str) -> String {
    format!("{focus}/cycle")
}

/// `namespace/name` of a remote, from one of its topics,
/// `<base>/remotes/<namespace>/<name>/<kind>`. The base can itself have a `remotes`
/// segment, so the last one counts. A topic of another form comes back whole, so a log
/// line still shows it.
pub fn remote_of(topic: &str) -> String {
    let parts: Vec<&str> = topic.split('/').collect();
    let found = (0..parts.len())
        .rev()
        .find(|&at| parts[at] == "remotes" && at + 2 < parts.len());
    match found {
        Some(at) => format!("{}/{}", parts[at + 1], parts[at + 2]),
        None => topic.to_string(),
    }
}

/// The topics of a list in the environment, one in each line.
pub fn lines(value: &str) -> Vec<String> {
    match value {
        "" => Vec::new(),
        value => value.split('\n').map(str::to_string).collect(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_remote_is_named_by_its_topic() {
        for (topic, remote) in [
            ("liken/media/remotes/house/sofa/events", "house/sofa"),
            ("remotes/media/remotes/house/sofa/focus", "house/sofa"),
            ("liken/media/remotes/house", "liken/media/remotes/house"),
            ("elsewhere", "elsewhere"),
        ] {
            assert_eq!(remote_of(topic), remote, "{topic}");
        }
    }

    #[test]
    fn a_list_keeps_the_place_of_an_empty_line() {
        assert_eq!(lines(""), Vec::<String>::new());
        assert_eq!(lines("a\n\nb"), ["a", "", "b"]);
    }
}
