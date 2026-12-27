// The queue serves the newest request first. A fast scroll then fills
// the art under the focus before the art it scrolled past.
//
// Page-size decodes hold one lane of their own: at most one is in flight,
// and a slot-size request passes a page-size one that waits. A page-size
// decode reads a source of up to several megapixels, and four of them at
// once dirtied four arenas on a one-gigabyte box.
//
// The ground and the logo of the page a person is on go before all of that.
// A page asks for its ground before it draws, so the newest-first order alone
// served the ground after every portrait and poster of the same page.

use std::collections::HashSet;
use std::hash::Hash;

/// When a request is served.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Turn {
    /// Before every request in its turn: the ground and the logo of the page
    /// on the screen.
    First,
    /// Newest first: every slot, and the ground of a page that may open next.
    InTurn,
}

// One queued request, the lane it belongs to, and when it is served.
struct Queued<K> {
    key: K,
    page: bool,
    turn: Turn,
}

pub(crate) struct RequestQueue<K> {
    stack: Vec<Queued<K>>,
    in_flight: HashSet<K>,
    // The page-size key a worker is decoding or storing. It blocks the page
    // lane until free clears it.
    page_in_flight: Option<K>,
}

impl<K> Default for RequestQueue<K> {
    fn default() -> Self {
        Self {
            stack: Vec::new(),
            in_flight: HashSet::new(),
            page_in_flight: None,
        }
    }
}

impl<K: Clone + Eq + Hash> RequestQueue<K> {
    #[cfg(test)]
    pub(super) fn idle(&self) -> bool {
        self.in_flight.is_empty()
    }

    // A key already queued moves to the top, a key already decoding is
    // left alone, and only a new key returns true to ask for a worker. The
    // last request says when the key is served.
    pub(crate) fn request(&mut self, key: K, page: bool, turn: Turn) -> bool {
        if self.in_flight.contains(&key) {
            if let Some(at) = self.stack.iter().position(|queued| queued.key == key) {
                let queued = self.stack.remove(at);
                self.stack.push(Queued { turn, ..queued });
            }
            return false;
        }
        self.in_flight.insert(key.clone());
        self.stack.push(Queued { key, page, turn });
        true
    }

    // The key stays in flight until finish, so a repeat request during
    // the decode does not queue it twice.
    //
    // The newest takeable request wins, among the first ones where there are
    // any. A page-size request is not takeable while another page-size decode
    // runs.
    pub(crate) fn take(&mut self) -> Option<K> {
        let lane_free = self.page_in_flight.is_none();
        let takeable = |queued: &Queued<K>| lane_free || !queued.page;
        let first = |queued: &Queued<K>| queued.turn == Turn::First && takeable(queued);
        let at = self
            .stack
            .iter()
            .rposition(first)
            .or_else(|| self.stack.iter().rposition(takeable))?;
        let queued = self.stack.remove(at);
        if queued.page {
            self.page_in_flight = Some(queued.key.clone());
        }
        Some(queued.key)
    }

    // Drop every request no worker has taken. A page that opens asks again
    // for all it needs, and the rest belonged to a page a person left.
    pub(crate) fn clear(&mut self) {
        for queued in self.stack.drain(..) {
            self.in_flight.remove(&queued.key);
        }
    }

    /// The decode of this key landed, so the key can be asked for again. A
    /// page-size key holds its lane still, because its pixels are in use
    /// until they are stored.
    pub(crate) fn finish(&mut self, key: &K) {
        self.in_flight.remove(key);
    }

    /// The work on this key is done, so the next page-size one can start.
    pub(crate) fn free(&mut self, key: &K) {
        if self.page_in_flight.as_ref() == Some(key) {
            self.page_in_flight = None;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{RequestQueue, Turn};

    #[test]
    fn serves_the_newest_request_first() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("a", false, Turn::InTurn));
        assert!(queue.request("b", false, Turn::InTurn));
        assert!(queue.request("c", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("c"));
        assert_eq!(queue.take(), Some("b"));
        assert_eq!(queue.take(), Some("a"));
        assert_eq!(queue.take(), None);
    }

    #[test]
    fn a_repeat_request_moves_to_the_top() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("a", false, Turn::InTurn));
        assert!(queue.request("b", false, Turn::InTurn));
        assert!(!queue.request("a", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("a"));
        assert_eq!(queue.take(), Some("b"));
        assert_eq!(queue.take(), None);
    }

    #[test]
    fn a_key_being_decoded_is_not_queued_again() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("a", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("a"));
        assert!(!queue.request("a", false, Turn::InTurn));
        assert_eq!(queue.take(), None);
        queue.finish(&"a");
        assert!(queue.request("a", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("a"));
    }

    #[test]
    fn one_page_size_request_is_in_flight_at_a_time() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("first", true, Turn::InTurn));
        assert!(queue.request("second", true, Turn::InTurn));
        assert_eq!(queue.take(), Some("second"));
        assert_eq!(queue.take(), None);
        queue.finish(&"second");
        assert_eq!(queue.take(), None, "the page is being stored");
        queue.free(&"second");
        assert_eq!(queue.take(), Some("first"));
        assert_eq!(queue.take(), None);
    }

    #[test]
    fn a_slot_request_passes_a_waiting_page_size_one() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("slot", false, Turn::InTurn));
        assert!(queue.request("page", true, Turn::InTurn));
        assert!(queue.request("newer page", true, Turn::InTurn));
        assert_eq!(queue.take(), Some("newer page"));
        assert_eq!(queue.take(), Some("slot"));
        assert_eq!(queue.take(), None);
        queue.finish(&"newer page");
        queue.free(&"newer page");
        assert_eq!(queue.take(), Some("page"));
    }

    // One frame of a wall that opens on its second slot: six slots drawn,
    // one row of six ahead. The focused poster decodes first, the rest of
    // the screen follows in reading order, and the row ahead decodes last.
    #[test]
    fn a_wall_s_frame_serves_the_focused_slot_first_and_the_row_ahead_last() {
        let mut queue = RequestQueue::default();
        for index in crate::views::asked(0..6, 6..12, Some(1)) {
            queue.request(index, false, Turn::InTurn);
        }
        let served: Vec<usize> = std::iter::from_fn(|| queue.take()).collect();
        assert_eq!(served, [1, 0, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11]);
    }

    // A second frame asks again for every slot that has not landed, and
    // the order holds, so a frame drawn while the decodes run does not
    // put the row ahead back in front of the screen.
    #[test]
    fn a_second_frame_keeps_the_order_of_the_first() {
        let mut queue = RequestQueue::default();
        for index in crate::views::asked(0..6, 6..12, Some(4)) {
            queue.request(index, false, Turn::InTurn);
        }
        assert_eq!(queue.take(), Some(4));
        for index in crate::views::asked(0..6, 6..12, Some(4)) {
            queue.request(index, false, Turn::InTurn);
        }
        let served: Vec<usize> = std::iter::from_fn(|| queue.take()).collect();
        assert_eq!(served, [0, 1, 2, 3, 5, 6, 7, 8, 9, 10, 11]);
    }

    // A page asks for its ground and its logo before it draws, and then for
    // its portraits. The page is served first all the same, and a ground asked
    // for ahead waits its turn.
    #[test]
    fn the_page_on_the_screen_is_served_before_everything_else() {
        let mut queue = RequestQueue::default();
        queue.request("a page that may open", true, Turn::InTurn);
        queue.request("ground", true, Turn::First);
        queue.request("logo", false, Turn::First);
        queue.request("portrait", false, Turn::InTurn);
        queue.request("frame", true, Turn::InTurn);
        assert_eq!(queue.take(), Some("logo"));
        assert_eq!(queue.take(), Some("ground"));
        queue.finish(&"ground");
        queue.free(&"ground");
        assert_eq!(queue.take(), Some("frame"));
        assert_eq!(queue.take(), Some("portrait"));
    }

    // The rest on a wall asks for a ground ahead, and the page then opens.
    #[test]
    fn a_ground_asked_for_ahead_is_served_first_once_its_page_opens() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("ground", true, Turn::InTurn));
        assert!(queue.request("poster", false, Turn::InTurn));
        assert!(!queue.request("ground", true, Turn::First));
        assert!(!queue.request("poster", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("ground"));
    }

    #[test]
    fn a_cleared_queue_keeps_only_the_decode_that_runs() {
        let mut queue = RequestQueue::default();
        queue.request("left", true, Turn::First);
        queue.request("running", false, Turn::First);
        assert_eq!(queue.take(), Some("running"));
        queue.clear();
        assert_eq!(queue.take(), None);
        assert!(!queue.request("running", false, Turn::First));
        assert!(queue.request("left", true, Turn::First));
    }

    #[test]
    fn a_finished_slot_leaves_the_page_lane_alone() {
        let mut queue = RequestQueue::default();
        assert!(queue.request("page", true, Turn::InTurn));
        assert!(queue.request("slot", false, Turn::InTurn));
        assert_eq!(queue.take(), Some("slot"));
        assert_eq!(queue.take(), Some("page"));
        queue.finish(&"slot");
        queue.free(&"slot");
        assert!(queue.request("other page", true, Turn::InTurn));
        assert_eq!(queue.take(), None);
    }
}
