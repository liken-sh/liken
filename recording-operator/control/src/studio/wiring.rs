//! The names of a Studio, checked and expanded.

use std::collections::{BTreeMap, BTreeSet};
use std::fmt;

use recording::{Group, StudioSpec};

/// What is wrong with the names of a Studio, or with a list of them.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Fault {
    /// The Studio has it, and its condition says it too.
    Wiring(String),
    /// The Studio has no such name.
    Unknown { list: &'static str, name: String },
    /// The list leaves nothing.
    NoChannels,
}

impl fmt::Display for Fault {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Wiring(message) => f.write_str(message),
            Self::Unknown { list, name } => write!(
                f,
                "{list} names {name:?}, which is not a channel or a group of the Studio"
            ),
            Self::NoChannels => f.write_str(
                "the selection leaves no channels, because exclude removes every channel that include selects",
            ),
        }
    }
}

/// One named channel and where it's plugged in.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct WiredChannel {
    /// The name of the entry of `spec.sources` that has the channel.
    pub source: String,
    pub number: i64,
    pub name: String,
}

/// A Studio whose names have been checked and expanded.
#[derive(Clone, Debug)]
pub struct Wiring {
    channels: Vec<WiredChannel>,
    /// The channels that each name selects. A channel selects itself.
    members: BTreeMap<String, BTreeSet<String>>,
}

impl Wiring {
    /// Checks the names of a Studio and expands its groups. The fault is the first one in the
    /// order of the spec.
    pub fn resolve(spec: &StudioSpec) -> Result<Self, Fault> {
        let mut wiring = Self {
            channels: Vec::new(),
            members: BTreeMap::new(),
        };
        let mut used = BTreeMap::new();
        let mut claim = |name: &str, what: String| match used.get(name) {
            Some(earlier) => Err(Fault::Wiring(format!(
                "the name {name:?} is used by {earlier} and by {what}, and each channel and group needs a name of its own"
            ))),
            None => {
                used.insert(name.to_owned(), what);
                Ok(())
            }
        };
        let mut entries = BTreeSet::new();
        for entry in &spec.sources {
            let source = entry.entry_name();
            if !entries.insert(source) {
                return Err(Fault::Wiring(format!(
                    "spec.sources has more than one entry named {source:?}"
                )));
            }
            let mut numbers = BTreeMap::new();
            for channel in &entry.channels {
                if let Some(earlier) = numbers.insert(channel.number, &channel.name) {
                    return Err(Fault::Wiring(format!(
                        "{earlier:?} and {:?} are both channel {} of {source:?}",
                        channel.name, channel.number
                    )));
                }
                claim(
                    &channel.name,
                    format!("channel {} of {source:?}", channel.number),
                )?;
                wiring.channels.push(WiredChannel {
                    source: source.into(),
                    number: channel.number,
                    name: channel.name.clone(),
                });
                wiring
                    .members
                    .insert(channel.name.clone(), [channel.name.clone()].into());
            }
        }
        let mut groups = BTreeMap::new();
        for group in &spec.groups {
            claim(&group.name, "a group".into())?;
            groups.insert(&*group.name, group);
        }
        for group in &spec.groups {
            wiring.expand(group, &groups, &mut Vec::new())?;
        }
        Ok(wiring)
    }

    /// Returns the channels of a group. `path` has the groups that led to this one, so a group
    /// that is already in it contains itself.
    fn expand(
        &mut self,
        group: &Group,
        groups: &BTreeMap<&str, &Group>,
        path: &mut Vec<String>,
    ) -> Result<BTreeSet<String>, Fault> {
        if let Some(known) = self.members.get(&group.name) {
            return Ok(known.clone());
        }
        if let Some(start) = path.iter().position(|each| *each == group.name) {
            path.push(group.name.clone());
            return Err(Fault::Wiring(format!(
                "the group {:?} contains itself: {}",
                group.name,
                path[start..].join(" > ")
            )));
        }
        path.push(group.name.clone());
        let mut found = BTreeSet::new();
        for member in &group.members {
            if let Some(channels) = self.members.get(member) {
                found.extend(channels.iter().cloned());
            } else if let Some(inner) = groups.get(&**member) {
                found.extend(self.expand(inner, groups, path)?);
            } else {
                return Err(Fault::Wiring(format!(
                    "the group {:?} has the member {member:?}, which is not a channel or a group of the Studio",
                    group.name
                )));
            }
        }
        path.pop();
        self.members.insert(group.name.clone(), found.clone());
        Ok(found)
    }

    /// Returns the channels that `include` names and `exclude` doesn't, each once and in the
    /// order of the wiring. An empty `include` selects every channel, and `exclude` applies
    /// last.
    pub fn select(
        &self,
        include: &[String],
        exclude: &[String],
    ) -> Result<Vec<WiredChannel>, Fault> {
        let mut selected = BTreeSet::new();
        if include.is_empty() {
            selected.extend(self.channels.iter().map(|channel| &channel.name));
        }
        for name in include {
            selected.extend(self.named("include", name)?);
        }
        for name in exclude {
            for channel in self.named("exclude", name)? {
                selected.remove(channel);
            }
        }
        if selected.is_empty() {
            return Err(Fault::NoChannels);
        }
        let ordered = self.channels.iter();
        Ok(ordered
            .filter(|channel| selected.contains(&channel.name))
            .cloned()
            .collect())
    }

    fn named(&self, list: &'static str, name: &str) -> Result<&BTreeSet<String>, Fault> {
        self.members.get(name).ok_or_else(|| Fault::Unknown {
            list,
            name: name.into(),
        })
    }
}

/// Checks a Studio and selects channels from it.
pub fn select(
    spec: &StudioSpec,
    include: &[String],
    exclude: &[String],
) -> Result<Vec<WiredChannel>, Fault> {
    Wiring::resolve(spec)?.select(include, exclude)
}
