//! What the ear hears in music that a program made up.

mod band;
mod clock;
mod drums;
mod guitar;
mod guitarist;
mod later;
mod levels;
mod recorded;
mod songs;
mod strikes;

use chord_ear::{Ear, Heard, SECOND, SecondNet, State};

/// The rate of the made-up music.
const RATE: usize = 12000;

/// How long after the ear a person hears a song through the splitter.
const SPLITTER_LATE: i64 = 65 * SECOND / 10;

const C: usize = 0;
const D: usize = 2;
const E: usize = 4;
const F: usize = 5;
const G: usize = 7;
const A: usize = 9;
const MINOR: usize = 12;

fn listens() -> Ear {
    Ear::new(RATE as u32).unwrap()
}

/// Returns an ear for a person who hears the sound later.
fn listens_with(net: impl SecondNet + Send + 'static) -> Ear {
    let mut ear = Ear::with_net(RATE as u32, Box::new(net)).unwrap();
    ear.later(true);
    ear
}

/// What a person knows who hears the sound so long after the ear.
fn known(ear: &Ear, late: i64) -> State {
    let mut state = State::default();
    ear.at(ear.heard() - late, &mut state);
    state
}

fn name(heard: Option<Heard>) -> &'static str {
    heard.map_or("nothing", |heard| heard.chord.name())
}

/// The names of the chords before now, of the one now, and of the next one.
fn names(state: &State) -> String {
    let past = state.past.iter().map(|heard| heard.chord.name());
    past.chain([name(state.now), name(state.next)])
        .collect::<Vec<_>>()
        .join(" ")
}
