//! A fault that comes again and again is in the log once.

#[derive(Default)]
pub struct LastFault(String);

impl LastFault {
    /// Returns whether this isn't the fault of the last time.
    pub fn is_news(&mut self, fault: &str) -> bool {
        let is_news = self.0 != fault;
        if is_news {
            fault.clone_into(&mut self.0);
        }
        is_news
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_another_fault_is_news() {
        let mut last = LastFault::default();
        let faults = ["no file", "no file", "no thread", "no thread", "no file"];
        let news = faults.map(|fault| last.is_news(fault));
        assert_eq!(news, [true, false, true, false, true]);
    }
}
