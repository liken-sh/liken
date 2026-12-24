// This screen's copies of the two stores beside the main ones. The operator
// publishes how many rows each table of a main copy has, the source counts
// this screen's rows against them, and each count sets the metrics. The
// catalog's count moves the mark in the strip too.

use super::Browser;
use crate::art::Art;
use crate::bus::totals::{self, Topics};
use crate::catalog::Source;
use crate::catalog::copy::Store;
use crate::metrics;
use crate::motion::Ring;

impl<S: Source, A: Art> Browser<S, A> {
    /// The browser that compares this screen's copies with the totals on
    /// these topics. A run with none draws no mark.
    pub fn with_totals(mut self, topics: Topics) -> Self {
        self.totals_topics = topics;
        self
    }

    // Take one message of the bus where it is on a topic of the totals. A
    // message that does not parse leaves the totals as they are.
    pub(super) fn totals_arrived(&mut self, topic: &str, payload: &[u8]) {
        let Some(store) = self.totals_topics.store(topic) else {
            return;
        };
        match totals::rows(payload) {
            Ok(rows) => {
                if rows.is_none() && store == Store::Catalog {
                    self.filling.take(None, self.clock);
                }
                self.source.expect(store, rows);
            }
            Err(error) => self
                .log
                .line(format!("ignoring the totals on {topic}: {error}")),
        }
    }

    // Take what the source counted. The answer is whether the mark changed
    // on a screen that somebody sees, which is a frame to draw.
    pub(super) fn count_landed(&mut self) -> bool {
        let before = self.filling;
        for (store, compared) in self.source.counted() {
            metrics::record_copy(store, &compared);
            if store == Store::Catalog {
                self.filling.take(compared.share(), self.clock);
            }
        }
        self.filling != before && self.refresh.shown()
    }

    // The mark of this frame, or nothing while the copy is whole.
    pub(super) fn ring(&self) -> Option<Ring> {
        self.filling.ring(self.clock)
    }
}
