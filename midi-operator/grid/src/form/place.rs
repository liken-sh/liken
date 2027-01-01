use clock::{LoopBar, Song};

/// Which bar of a song plays, for the circles of a form.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Place {
    /// Counts from 1, where the loop or the song began.
    pub bar: i64,
    /// The bars of the chord loop. A song without one counts as a loop of one bar.
    pub length: i64,
}

impl Place {
    /// Finds the place of the bar in `bar_number`. The clock counts 128 rounds of a loop,
    /// and then begins again, and no circle is longer than that.
    pub fn of(song: &Song) -> Self {
        song.loop_bar().map_or(
            Self {
                bar: song.bar_number.max(1),
                length: 1,
            },
            |said| Self {
                bar: said.round * said.length + said.place,
                length: said.length,
            },
        )
    }

    /// Whether a circle of so many bars ends in this one. The number is a power of 2.
    ///
    /// The last turn of a loop is always at its end. A loop that is at least twice as long
    /// as the circle has more than one, counted back from the end, and the bars that are
    /// left over make the first one longer. Otherwise, the circle is the loop, doubled until
    /// it's long enough.
    pub fn ends(self, circle: i64) -> bool {
        if self.length >= 2 * circle {
            let left = self.length - 1 - (self.bar - 1) % self.length;
            return left % circle == 0 && left / circle < self.length / circle;
        }
        let mut bars = self.length;
        while bars < circle {
            bars *= 2;
        }
        self.bar % bars == 0
    }

    /// The bars before this one in its circle of so many bars, the last one first.
    pub(super) fn before_in(self, circle: i64) -> impl Iterator<Item = Self> {
        let bars = (1..self.bar).rev().map(move |bar| Self { bar, ..self });
        bars.take_while(move |before| !before.ends(circle))
    }

    /// Returns which bar of a pattern with so many bars this is, from 1.
    pub fn bar_of(self, bars: i64) -> i64 {
        let said = LoopBar {
            place: (self.bar - 1) % self.length + 1,
            length: self.length,
            round: (self.bar - 1) / self.length,
            ..LoopBar::default()
        };
        said.pattern_bar(bars) + 1
    }
}
