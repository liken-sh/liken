//! The topics of the messages. Each is under the base of an operator's tree, and has the namespace.

/// In place of a name, this makes a filter for every Play, press, or person, as in
/// `topics.mark(EVERY)`.
pub const EVERY: &str = "+";

/// The topics of `library-operator` for one namespace.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Topics {
    base: String,
    namespace: String,
}

/// What a message under [`Topics`] is about.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Topic<'a> {
    Play { name: &'a str, kind: PlayKind },
    Recommendation(&'a str),
    Forget(&'a str),
}

/// The messages about one Play, or about one row of the store that no Play made.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum PlayKind {
    Audience,
    Outside,
    Mark,
    MarkSent,
    Final,
    Recorded,
}

const PLAY_KINDS: [PlayKind; 6] = [
    PlayKind::Audience,
    PlayKind::Outside,
    PlayKind::Mark,
    PlayKind::MarkSent,
    PlayKind::Final,
    PlayKind::Recorded,
];

impl PlayKind {
    fn word(self) -> &'static str {
        match self {
            Self::Audience => "audience",
            Self::Outside => "outside",
            Self::Mark => "mark",
            Self::MarkSent => "sent",
            Self::Final => "final",
            Self::Recorded => "recorded",
        }
    }
}

impl Topics {
    pub fn new(base: impl Into<String>, namespace: impl Into<String>) -> Self {
        Self {
            base: base.into(),
            namespace: namespace.into(),
        }
    }

    fn play(&self, name: &str, kind: PlayKind) -> String {
        format!(
            "{}/plays/{}/{name}/{}",
            self.base,
            self.namespace,
            kind.word()
        )
    }

    /// An [`Audience`](crate::Audience). Retained. The operator publishes and
    /// clears it.
    pub fn audience(&self, play: &str) -> String {
        self.play(play, PlayKind::Audience)
    }

    /// An [`OutsidePlay`](crate::OutsidePlay) from the jellyfin role. Not
    /// retained.
    pub fn outside(&self, play: &str) -> String {
        self.play(play, PlayKind::Outside)
    }

    /// A [`Mark`](crate::Mark) from the media browser, which names it. Retained.
    /// The recorder clears it a day after the press.
    pub fn mark(&self, name: &str) -> String {
        self.play(name, PlayKind::Mark)
    }

    /// The jellyfin role's note that Jellyfin has the mark. Retained, so the
    /// role doesn't send the mark again after a restart, over what a person
    /// changed in Jellyfin since. The role clears it with the mark.
    pub fn mark_sent(&self, name: &str) -> String {
        self.play(name, PlayKind::MarkSent)
    }

    /// A [`LastStatus`](crate::LastStatus). Retained. The operator publishes and
    /// clears it.
    pub fn last_status(&self, play: &str) -> String {
        self.play(play, PlayKind::Final)
    }

    /// A [`Recorded`](crate::Recorded). Retained. The recorder publishes it, and
    /// the operator clears it.
    pub fn recorded(&self, play: &str) -> String {
        self.play(play, PlayKind::Recorded)
    }

    /// A [`Press`](crate::Press) from the media browser, which names it.
    /// Retained. The recorder clears it once the store has it.
    pub fn recommendation(&self, name: &str) -> String {
        format!("{}/recommendations/{}/{name}", self.base, self.namespace)
    }

    /// The operator's request to every recorder to delete a person's rows. A
    /// Person has no namespace. Retained, and empty once it is done.
    pub fn forget(&self, person: &str) -> String {
        format!("{}/people/{person}/forget", self.base)
    }

    /// The recorder's answer that the person's rows in this namespace are gone.
    /// Retained.
    pub fn forgotten(&self, person: &str) -> String {
        format!("{}/people/{person}/forgotten/{}", self.base, self.namespace)
    }

    fn recorder(&self, kind: &str) -> String {
        format!("{}/progress/{}/{kind}", self.base, self.namespace)
    }

    /// `online` or `offline`, for the recorder. Retained, and its last will.
    pub fn availability(&self) -> String {
        self.recorder("availability")
    }

    /// The [`Totals`](crate::Totals) of the progress store. Retained.
    pub fn totals(&self) -> String {
        self.recorder("totals")
    }

    /// The recorder's [`StoreReport`](crate::StoreReport). Retained.
    pub fn store(&self) -> String {
        self.recorder("store")
    }

    /// What a topic is about, or None for one of another namespace or form.
    pub fn read<'a>(&self, topic: &'a str) -> Option<Topic<'a>> {
        let mut parts = topic
            .strip_prefix(&self.base)?
            .strip_prefix('/')?
            .split('/');
        let (branch, second) = (parts.next()?, parts.next()?);
        let (third, fourth) = (parts.next()?, parts.next());
        if parts.next().is_some() {
            return None;
        }
        let here = second == self.namespace;
        match (branch, fourth) {
            ("plays", Some(word)) if here && !third.is_empty() => PLAY_KINDS
                .into_iter()
                .find(|kind| kind.word() == word)
                .map(|kind| Topic::Play { name: third, kind }),
            ("recommendations", None) if here && !third.is_empty() => {
                Some(Topic::Recommendation(third))
            }
            ("people", None) if third == "forget" && !second.is_empty() => {
                Some(Topic::Forget(second))
            }
            _ => None,
        }
    }
}

/// The topics of `media-operator` for the Plays of one namespace, which the
/// playback pod writes.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PlaybackTopics {
    branch: String,
}

impl PlaybackTopics {
    pub fn new(base: &str, namespace: &str) -> Self {
        Self {
            branch: format!("{base}/plays/{namespace}/"),
        }
    }

    /// A [`Report`](crate::Report). Retained.
    pub fn status(&self, play: &str) -> String {
        format!("{}{play}/status", self.branch)
    }

    /// The Play whose status the topic carries.
    pub fn read_status<'a>(&self, topic: &'a str) -> Option<&'a str> {
        let play = topic.strip_prefix(&self.branch)?.strip_suffix("/status")?;
        (!play.is_empty() && !play.contains('/')).then_some(play)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn each_topic_reads_back_as_what_it_is_about() {
        let topics = Topics::new("liken/library", "den");
        let play = |kind| Some(Topic::Play { name: "film", kind });
        let cases = [
            (topics.audience("film"), play(PlayKind::Audience)),
            (topics.outside("film"), play(PlayKind::Outside)),
            (topics.mark("film"), play(PlayKind::Mark)),
            (topics.mark_sent("film"), play(PlayKind::MarkSent)),
            (topics.last_status("film"), play(PlayKind::Final)),
            (topics.recorded("film"), play(PlayKind::Recorded)),
            (
                topics.recommendation("press"),
                Some(Topic::Recommendation("press")),
            ),
            (topics.forget("ada"), Some(Topic::Forget("ada"))),
            (topics.forgotten("ada"), None),
            (topics.availability(), None),
            (topics.totals(), None),
            (topics.store(), None),
        ];
        for (topic, expected) in &cases {
            assert_eq!(topics.read(topic), *expected, "{topic}");
        }
        let other = Topics::new("liken/library", "attic");
        assert_eq!(other.read(&cases[0].0), None);
        assert_eq!(other.read(&cases[6].0), None);
        assert_eq!(other.read(&cases[7].0), cases[7].1);
    }

    #[test]
    fn a_topic_of_another_form_is_about_nothing() {
        let topics = Topics::new("liken/library", "den");
        for topic in [
            "liken/library",
            "liken/librarys/plays/den/film/mark",
            "liken/library/plays/den/film",
            "liken/library/plays/den//mark",
            "liken/library/plays/den/film/status",
            "liken/library/plays/den/film/mark/more",
            "liken/library/recommendations/den/",
            "liken/library/people//forget",
            "liken/media/plays/den/film/mark",
        ] {
            assert_eq!(topics.read(topic), None, "{topic}");
        }
    }

    #[test]
    fn a_status_topic_names_its_play() {
        let topics = PlaybackTopics::new("liken/media", "den");
        assert_eq!(topics.status(EVERY), "liken/media/plays/den/+/status");
        assert_eq!(topics.read_status(&topics.status("film")), Some("film"));
        for topic in [
            "liken/media/plays/den/film/availability",
            "liken/media/plays/den//status",
            "liken/media/plays/den/a/b/status",
            "liken/media/plays/attic/film/status",
        ] {
            assert_eq!(topics.read_status(topic), None, "{topic}");
        }
    }
}
