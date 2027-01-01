use super::{PAGE_CHORDS, PAGE_MAIN, Pages};
use crate::effects::Effect;
use crate::facts::Facts;
use crate::keys::{BACKSPACE, J, KeyPress, REPEATING, SPACE_BAR, name_of};
use crate::time::{Span, Time};

/// Is for a hit that nobody else would hear of: somebody can believe that the recording began.
const SPACE_TOO_LATE: &str = "The hit of the pad for space came too late, so it did nothing. The top says what space does now";

const FIRST_PAUSE: Span = Span::millis(260);
const SHORT_PAUSE: Span = Span::millis(55);
const SHORT_PAUSE_RUNNING: Span = Span::millis(180);

/// Slows down a key that somebody holds, and lets it get faster.
#[derive(Clone, Debug, Default)]
pub(super) struct HeldKey {
    code: u16,
    pause: Span,
    next: Time,
}

impl HeldKey {
    /// Whether a repeat of the kernel counts.
    fn goes_on(&mut self, now: Time, code: u16, shortest: Span) -> bool {
        if self.code != code || now < self.next {
            return false;
        }
        self.pause = (self.pause * 93 / 100).max(shortest);
        self.next = now + self.pause;
        true
    }
}

impl Pages {
    /// Does what a key does on the page that was open when somebody pressed it.
    pub fn press(&mut self, f: &Facts, k: &KeyPress) -> Vec<Effect> {
        let is_live = |page: &str| page == PAGE_MAIN || page == PAGE_CHORDS;
        let mut page = &*k.page;
        let id = self.id();
        if (k.code == SPACE_BAR || k.pad && k.code == J) && is_live(page) && is_live(&id) {
            // They do the same with an open bar and without one, and the bar can close by itself.
            // On the computer keyboard, J can be a letter of a chord.
            page = &id;
        }
        let late = k.pad && k.at < self.acted_at;
        let is_space = k.code == SPACE_BAR;
        if late && is_space && self.spaced_at >= k.at {
            // Somebody pressed space since, because the hit did nothing yet.
            return self.settle(f);
        }
        if page != id {
            if k.pad && is_space {
                self.complain(f, SPACE_TOO_LATE);
            }
            return Vec::new();
        }
        if late && (!is_space || self.page_id() != PAGE_MAIN) {
            // The hit waited in the network, and somebody pressed a key since. It was for what
            // the page showed before that, and could end what the key began. On the live view no
            // other key begins what space ends, so there it still counts.
            if is_space {
                self.complain(f, SPACE_TOO_LATE);
            }
            return self.settle(f);
        }
        self.do_press(f, k);
        self.settle(f)
    }

    /// Is [`Self::press`] for a key that is for this page.
    fn do_press(&mut self, f: &Facts, k: &KeyPress) {
        let is_space = k.code == SPACE_BAR;
        self.idle.use_now(f.now);
        let naming = self.field.is_some();
        self.clock.used_at = f.now;
        self.check_field(f);
        self.follow_chords(f);
        if k.pad {
            let then = f.when(k);
            let does = self.pad_word(&then, name_of(k.code), &self.actions(&then));
            // The live view asks for a session also when none can start, and then says why.
            if does.is_empty() && (!is_space || naming) {
                // The picture of the pads says that it does nothing.
                return;
            }
            if naming {
                self.drop_field(f, "");
                self.pad_closed = true;
            }
        }
        // A pad is never the next letter of a name, and the space bar has to end what a pad
        // began.
        if !k.pad && f.now < self.numb_until && !(is_space && self.pad_closed) {
            return;
        }
        if k.repeat {
            if !self.goes_on(f, k.code) {
                return;
            }
        } else {
            self.held = HeldKey {
                code: k.code,
                pause: FIRST_PAUSE,
                next: Time::NEVER,
            };
        }
        if self.field.is_some() {
            self.type_key(f, k);
            return;
        }
        let mut lost = String::new();
        if self.chords.is_some() {
            if self.type_chord(f, k) {
                self.acted_at = k.when(f.now);
                return;
            }
            lost.clone_from(&self.complaint);
        }
        if let Some(part) = self.part_on(f, k.code) {
            self.request(Effect::FlipPart { name: part.clone() });
            return;
        }
        let name = name_of(k.code);
        let then = f.when(k);
        let Some(act) = self
            .actions(&then)
            .remove(name)
            .filter(|_| name != "digit" || self.digits(f).contains(&k.row()))
        else {
            return;
        };
        if !k.repeat {
            self.acted_at = k.when(f.now);
            if is_space {
                self.spaced_at = self.acted_at;
            }
        }
        self.note.clear();
        self.complaint = lost;
        if !is_space {
            self.deaf_until = Time::NEVER;
        }
        if !matches!(name, "/" | "esc") {
            self.help = false;
        }
        if !matches!(name, "/" | "delete")
            && let Some(song) = &mut self.song
        {
            song.forget_removed();
        }
        act(self, f, k);
    }

    /// Whether a repeat of the kernel counts, for a key that somebody holds. In a field, only
    /// backspace goes on, as fast as in any other program.
    fn goes_on(&mut self, f: &Facts, code: u16) -> bool {
        let is_held_backspace = code == BACKSPACE && self.held.code == code;
        if self.field.is_some() {
            return is_held_backspace;
        }
        if let Some(field) = &self.chords {
            // Only the letters go fast. Otherwise a held key would empty the whole loop.
            return is_held_backspace && field.has_typed_letters();
        }
        // It is slower while a song plays, because each step is a jump of the player.
        let runs = self.song.as_ref().is_some_and(|song| song.run.is_some());
        let shortest = if runs {
            SHORT_PAUSE_RUNNING
        } else {
            SHORT_PAUSE
        };
        REPEATING.contains(&code) && self.held.goes_on(f.now, code, shortest)
    }
}
