//! What the server knows of PipeWire's graph: the nodes, the formats that they have, and the links
//! between them.

use serde::Deserialize;
use std::collections::BTreeMap;

/// The rate of a graph whose settings have none, which is PipeWire's default.
const RATE: u32 = 48_000;

/// The channels of a node that says nothing about them.
const CHANNELS: u32 = 2;

/// Which way the sound of an endpoint goes.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Direction {
    /// An output, whose monitor the tap records.
    Sink,
    /// An input.
    Source,
}

impl Direction {
    /// The direction of a node with this `media.class`. A video node, a MIDI node, and the stream
    /// of a client have other classes.
    pub fn of(media_class: &str) -> Option<Self> {
        match media_class {
            "Audio/Sink" => Some(Direction::Sink),
            "Audio/Source" => Some(Direction::Source),
            _ => None,
        }
    }

    /// The name in a request.
    pub fn name(self) -> &'static str {
        match self {
            Direction::Sink => "sink",
            Direction::Source => "source",
        }
    }
}

/// The rate and the channels that a tap records at.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Found {
    /// The number of the node in the graph.
    pub id: u32,
    /// Samples in a second.
    pub rate: u32,
    /// The channels of the node.
    pub channels: u32,
}

impl Found {
    /// The bytes of one sample of every channel.
    pub fn frame(&self) -> usize {
        (self.channels * crate::wav::SAMPLE) as usize
    }
}

/// What the stream of a tap is linked to.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Link {
    /// PipeWire makes the link a moment after the stream.
    Nothing,
    /// The node of the request, whatever else there is.
    Target,
    /// Only another node.
    Elsewhere,
}

#[derive(Debug)]
struct Node {
    name: String,
    direction: Direction,
    /// The rate and the channels that the node has while it runs, or 0.
    runs: (u32, u32),
    /// The channels that the hardware offers, or 0.
    offers: u32,
}

/// The endpoints and the links of a graph.
#[derive(Debug, Default)]
pub struct Graph {
    nodes: BTreeMap<u32, Node>,
    /// From the node with the sound to the one that gets it.
    links: BTreeMap<u32, (u32, u32)>,
    rate: Option<u32>,
}

impl Graph {
    /// Adds an endpoint.
    pub fn add_node(&mut self, id: u32, name: &str, direction: Direction) {
        let node = Node {
            name: name.to_string(),
            direction,
            runs: (0, 0),
            offers: 0,
        };
        self.nodes.insert(id, node);
    }

    /// Adds a link.
    pub fn add_link(&mut self, id: u32, from: u32, to: u32) {
        self.links.insert(id, (from, to));
    }

    /// Removes a node or a link.
    pub fn remove(&mut self, id: u32) {
        self.nodes.remove(&id);
        self.links.remove(&id);
    }

    /// Whether the graph still has the node.
    pub fn has(&self, id: u32) -> bool {
        self.nodes.contains_key(&id)
    }

    /// Sets the rate of the graph, from its settings.
    pub fn set_rate(&mut self, rate: u32) {
        self.rate = Some(rate).filter(|rate| *rate > 0);
    }

    /// Sets the format that a node runs at. A node can have several, and the first with a rate
    /// counts.
    pub fn set_format(&mut self, id: u32, rate: u32, channels: u32) {
        if let Some(node) = self.nodes.get_mut(&id).filter(|node| node.runs.0 == 0) {
            node.runs = match rate {
                0 => (0, 0),
                _ => (rate, channels),
            };
        }
    }

    /// Sets the channels that a node offers. The first number counts.
    pub fn set_offer(&mut self, id: u32, channels: u32) {
        if let Some(node) = self.nodes.get_mut(&id).filter(|node| node.offers == 0) {
            node.offers = channels;
        }
    }

    /// The node with this name and direction, and the format of a tap on it. A suspended node has
    /// no format, so a tap on it takes the channels of its hardware and the rate of the graph.
    pub fn find(&self, name: &str, direction: Direction) -> Option<Found> {
        let (id, node) = self
            .nodes
            .iter()
            .find(|(_, node)| node.name == name && node.direction == direction)?;
        let first = |numbers: [u32; 2], otherwise| {
            let found = numbers.into_iter().find(|number| *number > 0);
            found.unwrap_or(otherwise)
        };
        Some(Found {
            id: *id,
            rate: first([node.runs.0, self.rate.unwrap_or(0)], RATE),
            channels: first([node.runs.1, node.offers], CHANNELS),
        })
    }

    /// What the node `stream` gets its sound from.
    pub fn link(&self, stream: u32, target: u32) -> Link {
        let mut from = self.links.values().filter(|(_, to)| *to == stream);
        let first = from.next();
        match first {
            None => Link::Nothing,
            Some((node, _)) if *node == target => Link::Target,
            Some(_) if from.any(|(node, _)| *node == target) => Link::Target,
            Some(_) => Link::Elsewhere,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use Direction::{Sink, Source};

    fn endpoints() -> Graph {
        let mut graph = Graph::default();
        graph.add_node(40, "desk", Sink);
        graph.add_node(41, "desk", Source);
        graph.add_node(42, "theater", Sink);
        graph
    }

    #[test]
    fn a_node_is_found_by_its_name_and_its_direction() {
        let mut graph = endpoints();
        let id = |graph: &Graph, name, direction| graph.find(name, direction).map(|node| node.id);
        assert_eq!(id(&graph, "desk", Sink), Some(40));
        assert_eq!(id(&graph, "desk", Source), Some(41));
        assert_eq!(id(&graph, "theater", Source), None);
        assert_eq!(id(&graph, "des", Sink), None);
        assert!(graph.has(40));
        graph.remove(40);
        assert!(!graph.has(40));
        assert_eq!(id(&graph, "desk", Sink), None);
    }

    #[test]
    fn a_tap_has_the_format_of_the_node() {
        // The formats that it runs at, the channels that it offers, and the rate of the graph.
        for (runs, offers, settings, want) in [
            (&[(44_100, 6)][..], 2, 48_000, (44_100, 6)),
            (&[(0, 0), (96_000, 8), (48_000, 2)], 2, 48_000, (96_000, 8)),
            // A suspended node.
            (&[], 6, 44_100, (44_100, 6)),
            (&[], 0, 0, (48_000, 2)),
            // A bitstream has a rate and no channels.
            (&[(192_000, 0)], 2, 48_000, (192_000, 2)),
        ] {
            let mut graph = endpoints();
            graph.set_rate(settings);
            for (rate, channels) in runs {
                graph.set_format(42, *rate, *channels);
            }
            graph.set_offer(42, offers);
            let found = graph.find("theater", Sink).expect("the node");
            assert_eq!((found.rate, found.channels), want);
        }
    }

    #[test]
    fn a_stream_is_linked_to_the_node_or_to_another_one() {
        for (links, want) in [
            (&[][..], Link::Nothing),
            (&[(40, 99)], Link::Nothing),
            (&[(40, 80)], Link::Target),
            (&[(42, 80)], Link::Elsewhere),
            (&[(42, 80), (40, 80)], Link::Target),
            (&[(80, 40)], Link::Nothing),
        ] {
            let mut graph = endpoints();
            for (id, (from, to)) in (90..).zip(links) {
                graph.add_link(id, *from, *to);
            }
            assert_eq!(graph.link(80, 40), want, "with {links:?}");
        }
    }

    #[test]
    fn a_link_that_is_gone_counts_no_more() {
        let mut graph = endpoints();
        graph.add_link(90, 40, 80);
        graph.remove(90);
        assert_eq!(graph.link(80, 40), Link::Nothing);
    }

    #[test]
    fn only_an_audio_endpoint_has_a_direction() {
        assert_eq!(Direction::of("Audio/Sink"), Some(Sink));
        assert_eq!(Direction::of("Audio/Source"), Some(Source));
        for class in [
            "Stream/Output/Audio",
            "Video/Source",
            "Midi/Bridge",
            "Audio/Source/Virtual",
        ] {
            assert_eq!(Direction::of(class), None, "{class}");
        }
    }
}
