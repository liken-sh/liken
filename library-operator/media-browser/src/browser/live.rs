// The progress store's changes, read for the works a screen draws. Every
// writer of the store writes a row, and the screen pod's own progress agent
// names each play whose rows changed on its update stream once the row is
// in the file the browser reads. So a mark pressed on this screen, a mark
// pressed on another, a `Play`'s position, and an outside play from
// Jellyfin all reach every browser the same way, and a read that follows
// the event reads the row.
//
// A change is matched against the screen on top, and only that screen's
// progress is read again. The statement that reads the plays runs on the
// reader thread. media-operator writes a `Play`'s position about every
// 10 s, each write makes the next read run the whole statement again, and
// a screen that ran it on the frame thread would stall its frames that
// often while someone in the room watches elsewhere. So a touch asks the
// reader for the plays, and the screen keeps the bars it has. When the
// copy lands, the browser's source adopts it, and the screen reads its
// progress from it in memory. A source with no reader thread reads in
// place. A page reads its one work and the films of its
// strips, a wall reads the bars of its films, and a franchise page reads its
// members, because where the room stands in a franchise depends on every
// member. The home page reads its continue-watching row and the reach of
// its films, for a play that names anyone in the room, because every film
// poster on it draws how far each person got. A change to a work the screen
// does not draw costs the resolve of the play and nothing more.

use super::Browser;
use super::reader::Plays;
use crate::art::Art;
use crate::catalog::{Change, Source, Touched, Work};

impl<S: Source, A: Art> Browser<S, A> {
    // Read the progress of the screen on top again, where a play the stream
    // named reaches it. A play that names everyone in the room marks the
    // continue-watching row behind, and the row is read once the home page
    // is on top. A hidden screen reads nothing and holds one read of its
    // progress for the first pass it shows again.
    //
    // The answer is whether the screen on top changed, which is a frame to
    // draw.
    pub(super) fn touch(&mut self, touched: &[Touched]) -> bool {
        if touched.is_empty() {
            return false;
        }
        if !self.refresh.shown() {
            self.refresh.changed(Change::Progress);
            return false;
        }
        let people = self.audience.current(self.clock).to_vec();
        // Every film poster of the home page draws how far each person got,
        // so a play of any one of them marks the page behind, and the
        // continue-watching row's own read decides whether its cards move.
        if touched.iter().any(|play| play.reaches(&people)) {
            self.row_stale = true;
        }
        let Some(top) = self.stack.last() else {
            return false;
        };
        let drawn: Vec<Work> = touched
            .iter()
            .filter(|play| play.reaches(&people))
            .flat_map(|play| play.works.iter())
            .filter(|(library, item)| top.draws_progress_of(library, item))
            .cloned()
            .collect();
        if drawn.is_empty() {
            return false;
        }
        if self.reader.threaded()
            && let Some(at) = self.source.versions()
        {
            self.reader.ask_plays(at, people, drawn);
            return false;
        }
        self.read_people();
        true
    }

    // The plays a touch asked the reader for, landed. The screen on top
    // reads its progress from them, where it still draws one of the works
    // and the room is the one they were read for. An answer for a room that
    // changed, or for a screen that was left, is dropped: the screen on top
    // read its own progress when it opened or when the room changed.
    //
    // The source refuses a copy when either file moved after the ask. The
    // write that moved it can be any play of anyone, or a commit the agent
    // synced with no event, and nothing else asks again for it, so the
    // browser asks again at the versions of now. Each further refusal needs
    // another write inside the next read, so the asking ends when the
    // writes pause for one read.
    pub(super) fn landed_plays(&mut self, plays: Plays) {
        let people = self.audience.current(self.clock).to_vec();
        if plays.people != people {
            return;
        }
        let Some(copy) = plays.copy else {
            return;
        };
        let Some(top) = self.stack.last() else {
            return;
        };
        if !plays
            .works
            .iter()
            .any(|(library, item)| top.draws_progress_of(library, item))
        {
            return;
        }
        if !self.source.adopt_plays(copy, plays.at) {
            if let Some(at) = self.source.versions() {
                self.reader.ask_plays(at, people, plays.works);
            }
            return;
        }
        self.read_people();
    }

    // Read every progress the screen on top draws, for a change no play
    // names: a stream that dropped, or plays that changed while the screen
    // was hidden. The continue-watching row is marked behind with it.
    pub(super) fn progress_again(&mut self) -> bool {
        self.row_stale = true;
        self.settle_recommendations();
        self.read_people();
        !self.stack.is_empty()
    }

    // Read what the screen on top draws about the people at the screen: how
    // far they got, and who recommended what to whom.
    pub(super) fn read_people(&mut self) {
        let room = self.audience.room(self.clock);
        let viewers = self.audience.viewers(self.clock);
        if let Some(top) = self.stack.last_mut() {
            top.read_progress(&mut self.source, &room.here, &viewers);
            top.read_recommendations(&mut self.source, &room);
        }
    }

    // Ask the reader for the rows about the people at the screen alone, where
    // they are behind and the home page is on top. A page over the home page
    // leaves them behind, and back reads them, so a play upstairs costs a
    // screen that shows a page nothing.
    //
    // The answer is whether the rows landed, which is a frame to draw.
    pub(super) fn refresh_row(&mut self) -> bool {
        if !self.row_stale || !self.stack.is_empty() {
            return false;
        }
        self.row_stale = false;
        let room = self.audience.room(self.clock);
        let viewers = self.audience.viewers(self.clock);
        self.reader.ask_rows(&mut self.source, room, viewers);
        self.landed_home()
    }
}
