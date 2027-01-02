//! The people that a provider credits for a title.

use volume::{BilledPerson, Ids};

/// One person, with the ids that name their directory in `.contributors/`.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct CreditedPerson {
    pub name: String,
    /// Empty where the provider has none. The name is then all that says who it is.
    pub ids: Ids,
}

/// One person of the cast.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct CreditedActor {
    pub name: String,
    pub role: String,
    /// The place in the billing.
    pub order: i64,
    /// The address of the provider's picture, and empty where it has none.
    pub thumb: String,
    pub ids: Ids,
}

impl CreditedActor {
    pub fn person(&self) -> CreditedPerson {
        CreditedPerson {
            name: self.name.clone(),
            ids: self.ids.clone(),
        }
    }
}

/// Everybody that one answer credits.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct TitleCredits {
    pub cast: Vec<CreditedActor>,
    pub directors: Vec<CreditedPerson>,
    pub writers: Vec<CreditedPerson>,
    /// Everybody with their department and job, where the provider says those.
    pub billing: Vec<BilledPerson>,
}
