// The recommendations a person sends from the page of a title. The page asks
// for the picker, the browser raises it over the stack, and the link at its
// foot sends the choice. The press is on the page at once, because the source
// draws the presses that the store does not have yet. The store's own changes
// come back from the follower of the store, as a play's position does,
// whichever screen sent them.

use super::{Browser, lines};
use crate::art::Art;
use crate::bus::recommend::{Choice, Presses, Sent};
use crate::catalog::{Change, Source, Touched, Work};
use crate::log::opaque;
use crate::screens::Screen;
use crate::screens::recommend::Subject;
use crate::screens::recommend::picker::{Answer, Layer, Picker};

/// What the browser holds for the recommendations of this screen: the presses
/// the store does not have yet, the picker while it is up, and the film whose
/// end the page under it still has to answer.
#[derive(Debug, Default)]
pub struct Recommending {
    presses: Presses,
    pub(super) picker: Option<Picker>,
    // The film this browser asked for last, which the player shows until it
    // goes idle.
    asked: Option<Work>,
    // The film that ended, until a press or the read that says the people at
    // the screen finished it.
    ended: Option<Work>,
}

impl Recommending {
    /// The recommendations of a run that publishes them under this branch of
    /// the tree, from the screen of this `Player`.
    pub fn new(branch: String, player: String) -> Self {
        Self {
            presses: Presses::new(branch, player),
            ..Self::default()
        }
    }
}

impl<S: Source, A: Art> Browser<S, A> {
    // Raise the picker of who would like this title. It asks how far each
    // person got in it here, because a person who saw a title can still have
    // it recommended, and the picker says that they did.
    pub(super) fn raise_recommend(&mut self, subject: Subject) {
        let named = opaque(&subject.id).to_string();
        self.recommending.picker = self.recommend_picker(subject);
        self.did(format!("asked who would like {named}"));
    }

    // The picker over the people who are away now, or nothing where nobody is.
    fn recommend_picker(&mut self, subject: Subject) -> Option<Picker> {
        let room = self.audience.room(self.clock);
        let absent = room.absent();
        if absent.is_empty() || room.here.is_empty() {
            return None;
        }
        let got = self.source.got(&subject.library, &subject.id, &absent);
        let stands = self
            .source
            .recommendations(&subject.library, &subject.id, &room);
        let chosen: Vec<String> = stands.to.into_iter().map(|given| given.person).collect();
        Some(Picker::open(subject, room, got, &chosen))
    }

    // The picker as a layer over the stack, while it is up.
    pub(super) fn recommend_layer(&self) -> Option<Layer<'_>> {
        self.recommending.picker.as_ref().map(|picker| Layer {
            picker,
            people: self.audience.known(),
            faces: &self.faces,
        })
    }

    // Take a new `Person` list under a picker that is up. The people a person
    // chose stay chosen.
    pub(super) fn reoffer(&mut self) {
        let Some(before) = self.recommending.picker.take() else {
            return;
        };
        self.recommending.picker = self
            .recommend_picker(before.subject.clone())
            .map(|picker| picker.resumed(&before));
    }

    // One press on the picker. Its line names the person the press chose or
    // took out, as the person picker's line does.
    pub(super) fn on_recommend(&mut self, name: &str) {
        let width = self.bounds().width;
        let Some(picker) = &mut self.recommending.picker else {
            return;
        };
        let before = picker.chosen();
        match picker.key(name, width) {
            Some(Answer::Left) => {
                self.recommending.picker = None;
                self.did("left the picker of who would like it, and recommended nothing");
            }
            Some(Answer::Chose(chosen)) => {
                if let Some(picker) = self.recommending.picker.take() {
                    self.recommend(&picker, &chosen);
                }
            }
            None => {
                let after = picker.chosen();
                let added = after.iter().find(|name| !before.contains(name));
                let removed = before.iter().find(|name| !after.contains(name));
                let line = match (added, removed) {
                    (Some(name), _) => format!("chose {name} in the picker of who would like it"),
                    (None, Some(name)) => {
                        format!("took {name} out of the picker of who would like it")
                    }
                    (None, None) => return,
                };
                self.did(line);
            }
        }
    }

    // Send what the picker chose, and draw the page from it.
    fn recommend(&mut self, picker: &Picker, chosen: &[String]) {
        let subject = &picker.subject;
        let asked = format!(
            "recommend {} in {} from {} to {}",
            opaque(&subject.id),
            subject.library,
            lines::people(&picker.room.here),
            lines::people(chosen)
        );
        self.did(format!("chose who would like {}", opaque(&subject.id)));
        let version = match self.position_clock.issue(
            crate::catalog::progress::Version::now(),
            self.source.observed_position(),
        ) {
            Ok(version) => version,
            Err(error) => {
                self.log.line(format!(
                    "{asked}: sent nothing, because the press has no version: {error}"
                ));
                return;
            }
        };
        let sent = self.recommending.presses.choose(
            &mut self.source,
            self.bus.as_deref(),
            &Choice {
                library: &subject.library,
                id: &subject.id,
                kind: subject.kind,
                room: &picker.room,
                chosen,
            },
            &version,
            (self.now)(),
        );
        self.log.line(match sent {
            Sent::Unchanged => format!("{asked}: sent nothing, because nothing changed"),
            Sent::Not(why) => format!("{asked}: sent nothing, because {why}"),
            Sent::Sent { given, taken } => {
                format!("{asked}: sent it for {given} more, and took it back from {taken}")
            }
        });
        self.read_people();
    }

    // Publish the presses the store does not have yet again. A session of the
    // bus that starts can be with a broker that lost a press in a restart.
    pub(super) fn republish_recommendations(&self) {
        if let Some(bus) = &self.bus {
            self.recommending.presses.republish(bus.as_ref());
        }
    }

    // Read the recommendations again that the store changed. The home page's
    // strip is read once the home page is on top, and the page of a title at
    // once. A hidden screen holds one read for the first pass it shows again.
    // The answer is whether the screen on top changed.
    pub(super) fn retold(&mut self, touched: &[Touched]) -> bool {
        if touched.is_empty() {
            return false;
        }
        self.recommending.presses.settle(&mut self.source);
        if !self.refresh.shown() {
            self.refresh.changed(Change::Progress);
            return false;
        }
        let room = self.audience.room(self.clock);
        let reaching: Vec<&Touched> = touched
            .iter()
            .filter(|change| change.reaches(&room.here))
            .collect();
        self.row_stale |= !reaching.is_empty();
        let Some(top) = self.stack.last_mut() else {
            return false;
        };
        let drawn = reaching
            .iter()
            .flat_map(|change| change.works.iter())
            .any(|(library, item)| top.draws_recommendations_of(library, item));
        if drawn {
            top.read_recommendations(&mut self.source, &room);
        }
        drawn
    }

    // The progress store changed in a way nothing names, so any press can have
    // reached it.
    pub(super) fn settle_recommendations(&mut self) {
        self.recommending.presses.settle(&mut self.source);
    }

    // The play this browser asked for: a film, or nothing that a page has to
    // answer the end of.
    pub(super) fn asked_for(&mut self, film: Option<Work>) {
        self.recommending.asked = film;
    }

    // The player went idle after it played.
    pub(super) fn film_ended(&mut self) {
        self.recommending.ended = self.recommending.asked.take();
    }

    // A person moved on, so the end of a film moves no focus any more.
    pub(super) fn moved_on(&mut self) {
        self.recommending.ended = None;
    }

    // Put focus on the mark that recommends the film that just ended, once
    // the page on top is that film's and the store says that the people at the
    // screen finished it. The film's last position can arrive before the
    // player goes idle or after it, so every pass asks until a press. The
    // answer is whether focus moved.
    pub(super) fn offer_after_the_film(&mut self) -> bool {
        let Some((library, id)) = &self.recommending.ended else {
            return false;
        };
        let Some(Screen::Movie(page)) = self.stack.last_mut() else {
            return false;
        };
        if page.library != *library || page.id != *id || !page.finished() {
            return false;
        }
        self.recommending.ended = None;
        true
    }
}
