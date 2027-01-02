//! The input nodes of the controller. The claim of the pod puts them into the container
//! under their paths on the machine, and the pod doesn't know which these are. So the
//! program opens every node and keeps the ones that have something to bind.

use std::collections::BTreeSet;
use std::io;
use std::path::Path;

use evdev::{Codes, Device, Kind};
use serde::Serialize;
use tokio::io::AsyncRead;

use super::names;

/// What a node says about itself.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct About {
    /// The name of the node in the log: the one of its file, and the one of the device.
    pub label: String,
    keys: Codes,
    axes: Codes,
}

impl About {
    pub fn new(path: &Path, name: &str, keys: Codes, axes: Codes) -> Self {
        let file = path.file_name().unwrap_or_default().to_string_lossy();
        Self {
            label: format!("{file} {name:?}"),
            keys,
            axes,
        }
    }

    fn hats(&self) -> impl Iterator<Item = u16> {
        let hats = names::HATS.iter().map(|&(code, _)| code);
        hats.filter(|&code| self.axes.has(code))
    }

    /// Whether a `Keymap` can bind anything of the node. Discovery mode keeps every node,
    /// so a person sees the events of the other ones too.
    pub fn is_kept(&self, discovery: bool) -> bool {
        discovery || self.keys.iter().next().is_some() || self.hats().next().is_some()
    }

    /// The line of the log that says why the program keeps the node or not.
    pub fn verdict(&self, discovery: bool) -> String {
        let verdict = if self.is_kept(discovery) {
            "keep"
        } else {
            "reject"
        };
        let has = has(self.keys.iter().count(), self.hats().count());
        format!("{} {verdict}: {has}", self.label)
    }
}

/// The message of the topic `codes`: what the controller has, for the operator, which says
/// in the status of the `Remote` which of it has no key.
#[derive(Debug, Default, PartialEq, Eq, Serialize)]
pub struct Declared {
    #[serde(skip_serializing_if = "BTreeSet::is_empty")]
    keys: BTreeSet<u16>,
    #[serde(skip_serializing_if = "BTreeSet::is_empty")]
    axes: BTreeSet<u16>,
}

impl Declared {
    /// Two nodes of one controller can have the same code.
    pub fn of<'a>(nodes: impl IntoIterator<Item = &'a About>) -> Self {
        let mut declared = Self::default();
        for node in nodes {
            declared.keys.extend(node.keys.iter());
            declared.axes.extend(node.hats());
        }
        declared
    }

    pub fn count(&self) -> String {
        has(self.keys.len(), self.axes.len())
    }
}

fn has(keys: usize, hats: usize) -> String {
    let keys = count(keys, "key code", "key codes");
    format!("{keys}, {}", count(hats, "hat axis", "hat axes"))
}

pub fn count(count: usize, one: &str, many: &str) -> String {
    match count {
        0 => format!("no {many}"),
        1 => format!("1 {one}"),
        _ => format!("{count} {many}"),
    }
}

/// An open node. In a test, a pipe gives the events.
pub struct Node {
    pub about: About,
    pub events: Box<dyn AsyncRead + Unpin>,
}

/// The nodes to read, and what one look at all of them has for the log.
#[derive(Default)]
pub struct Scan {
    pub nodes: Vec<Node>,
    pub verdicts: Vec<String>,
    pub problems: Vec<String>,
}

/// Opens the nodes of a directory. One that doesn't open, or is no input device, is left
/// out.
pub fn scan(directory: &Path, discovery: bool) -> Scan {
    let mut scan = Scan::default();
    for path in evdev::paths(directory) {
        let Ok((device, about)) = open(&path) else {
            continue;
        };
        scan.add(about, discovery, || {
            let restricted = restrict(&device, discovery);
            (restricted, device.events())
        });
    }
    scan
}

impl Scan {
    /// Adds a node, and starts to read it when there is a reason to. A kernel that refuses
    /// the masks sends every event, and the program then drops what it has no use for.
    pub fn add<Events>(
        &mut self,
        about: About,
        discovery: bool,
        start: impl FnOnce() -> (io::Result<()>, io::Result<Events>),
    ) where
        Events: AsyncRead + Unpin + 'static,
    {
        self.verdicts.push(about.verdict(discovery));
        if !about.is_kept(discovery) {
            return;
        }
        let (restricted, events) = start();
        if let Err(error) = restricted {
            self.problems.push(format!(
                "the kernel refused the event mask of {}, so the pod reads every event type the node reports: {error}",
                about.label
            ));
        }
        if let Ok(events) = events {
            let events = Box::new(events);
            self.nodes.push(Node { about, events });
        }
    }
}

fn open(path: &Path) -> io::Result<(Device, About)> {
    let device = Device::open(path)?;
    let keys = device.codes(Kind::Keys)?;
    let axes = device.codes(Kind::Axes)?;
    // A node that doesn't say its name has events too.
    let name = device.name().unwrap_or_default();
    Ok((device, About::new(path, &name, keys, axes)))
}

/// Discovery mode shows a person everything that the device sends.
pub fn restrict(device: &Device, discovery: bool) -> io::Result<()> {
    if discovery {
        return Ok(());
    }
    let mut masks = names::masks().into_iter();
    masks.try_for_each(|(kind, codes)| device.allow(kind, &codes))
}
