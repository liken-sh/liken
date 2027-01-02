//! A key or a token.

use std::fmt;

use super::query::escaped;

/// What stands in a text in place of a secret.
const REDACTED: &str = "[redacted]";

/// A text that no log and no error may have. `{:?}` doesn't show it.
#[derive(Clone, PartialEq, Eq)]
pub struct Secret(String);

impl Secret {
    pub fn new(text: impl Into<String>) -> Self {
        Secret(text.into())
    }

    /// Returns the secret, for the request that needs it and for nothing else.
    pub fn expose(&self) -> &str {
        &self.0
    }

    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }

    /// Takes the secret out of a text, also where it stands as an address has it.
    pub fn redacted_from(&self, text: &str) -> String {
        if self.0.is_empty() {
            return text.to_string();
        }
        text.replace(&escaped(&self.0), REDACTED)
            .replace(&self.0, REDACTED)
    }
}

impl fmt::Debug for Secret {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str(REDACTED)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_secret_leaves_a_text_in_both_of_its_forms() {
        let key = Secret::new("a b/c");
        assert_eq!(
            key.redacted_from("a b/c and a+b%2Fc"),
            "[redacted] and [redacted]"
        );
        assert_eq!(format!("{key:?}"), "[redacted]");
        assert_eq!(key.expose(), "a b/c");
    }

    #[test]
    fn no_secret_changes_no_text() {
        assert!(Secret::new("").is_empty());
        assert_eq!(Secret::new("").redacted_from("a text"), "a text");
    }
}
