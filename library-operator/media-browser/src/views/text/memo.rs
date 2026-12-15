// A small cache for one kind of value the draw path asks for again on
// every frame. A screen holds a few dozen strings, and the cache clears
// when it fills, so a browser that walks the whole catalog never grows
// its memory with what it has measured.

use std::cell::RefCell;
use std::collections::HashMap;
use std::hash::Hash;

pub(super) struct Memo<K, V> {
    limit: usize,
    entries: RefCell<HashMap<K, V>>,
}

impl<K: Clone + Eq + Hash, V: Clone> Memo<K, V> {
    pub(super) fn new(limit: usize) -> Self {
        Self {
            limit,
            entries: RefCell::new(HashMap::new()),
        }
    }

    pub(super) fn get(&self, key: K, make: impl FnOnce() -> V) -> V {
        if let Some(value) = self.entries.borrow().get(&key) {
            return value.clone();
        }
        let value = make();
        let mut entries = self.entries.borrow_mut();
        if entries.len() >= self.limit {
            entries.clear();
        }
        entries.insert(key, value.clone());
        value
    }
}

#[cfg(test)]
mod tests {
    use super::Memo;

    #[test]
    fn a_key_already_made_is_answered_without_making_it_again() {
        let memo = Memo::new(2);
        assert_eq!(memo.get("a", || 1), 1);
        assert_eq!(memo.get("a", || 2), 1);
    }

    #[test]
    fn a_full_cache_starts_again() {
        let memo = Memo::new(2);
        memo.get("a", || 1);
        memo.get("b", || 2);
        assert_eq!(memo.get("c", || 3), 3);
        assert_eq!(memo.entries.borrow().len(), 1);
    }
}
