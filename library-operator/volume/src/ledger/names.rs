//! The ids of a title and the names of its providers.

use std::collections::BTreeMap;
use std::ops::{Deref, DerefMut};

use crate::yaml::float;
use crate::yaml::{Fault, Field, Node, Plain, Unknown, Value};

/// The ids of a title or a person, by provider.
#[derive(Clone, Debug, Default, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub struct Ids(pub BTreeMap<String, String>);

impl Deref for Ids {
    type Target = BTreeMap<String, String>;

    fn deref(&self) -> &Self::Target {
        &self.0
    }
}

impl DerefMut for Ids {
    fn deref_mut(&mut self) -> &mut Self::Target {
        &mut self.0
    }
}

impl<const N: usize> From<[(&str, &str); N]> for Ids {
    fn from(ids: [(&str, &str); N]) -> Self {
        ids.into_iter()
            .map(|(provider, id)| (provider.to_owned(), id.to_owned()))
            .collect()
    }
}

impl FromIterator<(String, String)> for Ids {
    fn from_iter<T: IntoIterator<Item = (String, String)>>(ids: T) -> Self {
        Self(ids.into_iter().collect())
    }
}

impl Field for Ids {
    // An id is a number or a text, also one that a person wrote in quotes.
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        let id = |node: &Node| {
            Ok(match node.plain()? {
                Plain::Null => "<nil>".to_owned(),
                Plain::Bool(value) => value.to_string(),
                Plain::Int(value) => value.to_string(),
                Plain::Large(value) => value.to_string(),
                Plain::Float(value) if value.is_finite() => float::written(&format!("{value:e}")),
                _ => node.text()?,
            })
        };
        let fields = node.fields()?.into_iter();
        fields.map(|(name, node)| Ok((name, id(node)?))).collect()
    }

    fn value(&self) -> Value {
        let id = |(provider, id): (&String, &String)| (provider.clone(), Value::Id(id.clone()));
        Value::Flow(self.iter().map(id).collect())
    }

    fn absent(&self) -> bool {
        self.is_empty()
    }
}

/// The providers that answered. One is written as a name, and several as a list.
#[derive(Clone, Debug, Default, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub struct Names(pub Vec<String>);

impl Names {
    pub fn one(name: impl Into<String>) -> Self {
        Self(vec![name.into()])
    }

    /// Whether this provider answered, alone or with others.
    pub fn has(&self, name: &str) -> bool {
        self.iter().any(|held| held == name)
    }

    /// Whether this provider alone answered.
    pub fn is(&self, name: &str) -> bool {
        matches!(&self.0[..], [only] if only == name)
    }
}

impl Deref for Names {
    type Target = Vec<String>;

    fn deref(&self) -> &Self::Target {
        &self.0
    }
}

impl DerefMut for Names {
    fn deref_mut(&mut self) -> &mut Self::Target {
        &mut self.0
    }
}

impl From<Vec<String>> for Names {
    fn from(names: Vec<String>) -> Self {
        Self(names)
    }
}

impl Field for Names {
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        if node.plain()? == Plain::None {
            return Vec::read(node, unknown).map(Self);
        }
        node.text().map(Self::one)
    }

    fn value(&self) -> Value {
        match &self.0[..] {
            [name] => name.value(),
            _ => self.0.value(),
        }
    }

    fn absent(&self) -> bool {
        self.is_empty()
    }
}
