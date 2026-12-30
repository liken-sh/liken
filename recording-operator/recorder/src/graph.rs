//! What the recorder knows of PipeWire's graph: the nodes, their ports,
//! and the links between them.
//!
//! WirePlumber links the recorder's stream to the source. The recorder
//! checks each link before it reports that it's capturing, because a
//! port without a link delivers silence, and a wrong link records
//! another instrument.

use std::collections::BTreeMap;

/// The direction of a port, seen from its node.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Direction {
    Input,
    Output,
}

/// One object of the graph, as PipeWire's registry announces it.
#[derive(Clone, Debug, PartialEq)]
pub enum Object {
    Node {
        name: String,
    },
    Port {
        node: u32,
        direction: Direction,
        /// The port's number on its node, from 0. The ports of an audio
        /// interface are in the order of its channels.
        number: u32,
        /// A monitor port repeats what a node receives. It isn't a
        /// channel.
        monitor: bool,
    },
    Link {
        output: u32,
        input: u32,
    },
}

#[derive(Debug, Default)]
pub struct Graph {
    objects: BTreeMap<u32, Object>,
}

impl Graph {
    pub fn add(&mut self, id: u32, object: Object) {
        self.objects.insert(id, object);
    }

    pub fn remove(&mut self, id: u32) {
        self.objects.remove(&id);
    }

    /// The id of the node with this name.
    pub fn node(&self, name: &str) -> Option<u32> {
        self.objects.iter().find_map(|(id, object)| match object {
            Object::Node { name: found } if found == name => Some(*id),
            _ => None,
        })
    }

    /// The ids of a node's ports, in the order of its channels.
    fn ports(&self, node: u32, direction: Direction) -> Vec<u32> {
        let mut ports: Vec<(u32, u32)> = self
            .objects
            .iter()
            .filter_map(|(id, object)| match object {
                Object::Port {
                    node: owner,
                    direction: found,
                    number,
                    monitor: false,
                } if *owner == node && *found == direction => Some((*number, *id)),
                _ => None,
            })
            .collect();
        ports.sort_unstable();
        ports.into_iter().map(|(_, id)| id).collect()
    }

    /// The number of channels that a node delivers.
    pub fn channels(&self, node: u32) -> u32 {
        self.ports(node, Direction::Output).len() as u32
    }

    /// The number of channels that a node plays.
    pub fn played_channels(&self, node: u32) -> u32 {
        self.ports(node, Direction::Input).len() as u32
    }

    /// Whether each channel of `stream` is linked to the same channel of
    /// `sink`. Other programs can play there too.
    pub fn plays_on(&self, stream: u32, sink: u32) -> bool {
        let outputs = self.ports(stream, Direction::Output);
        let inputs = self.ports(sink, Direction::Input);
        let has = |output: u32, input: u32| {
            let link = Object::Link { output, input };
            self.objects.values().any(|object| *object == link)
        };
        !outputs.is_empty()
            && outputs.len() == inputs.len()
            && outputs.iter().zip(&inputs).all(|(o, i)| has(*o, *i))
    }

    /// Whether each channel of `source` is linked to the same channel of
    /// `stream`, and nothing else is linked to the stream.
    pub fn is_linked(&self, source: u32, stream: u32) -> bool {
        let outputs = self.ports(source, Direction::Output);
        let inputs = self.ports(stream, Direction::Input);
        let mut want: Vec<(u32, u32)> = outputs.iter().copied().zip(inputs.clone()).collect();
        let mut have: Vec<(u32, u32)> = self
            .objects
            .values()
            .filter_map(|object| match object {
                Object::Link { output, input } if inputs.contains(input) => Some((*output, *input)),
                _ => None,
            })
            .collect();
        want.sort_unstable();
        have.sort_unstable();
        !want.is_empty() && outputs.len() == inputs.len() && want == have
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SOURCE: u32 = 30;
    const STREAM: u32 = 60;

    fn port(node: u32, direction: Direction, number: u32) -> Object {
        Object::Port {
            node,
            direction,
            number,
            monitor: false,
        }
    }

    fn link(output: u32, input: u32) -> Object {
        Object::Link { output, input }
    }

    /// A source with three channels and a stream with three. The ids of
    /// the ports aren't in the order of the channels.
    fn linked() -> Graph {
        let mut graph = Graph::default();
        let name = |name: &str| Object::Node { name: name.into() };
        graph.add(SOURCE, name("mixer"));
        graph.add(STREAM, name("recorder"));
        for (id, number) in [(33, 0), (32, 1), (31, 2)] {
            graph.add(id, port(SOURCE, Direction::Output, number));
        }
        for number in 0..3 {
            graph.add(61 + number, port(STREAM, Direction::Input, number));
        }
        graph.add(90, link(33, 61));
        graph.add(91, link(32, 62));
        graph.add(92, link(31, 63));
        graph
    }

    #[test]
    fn a_node_is_found_by_its_name_until_it_is_removed() {
        let mut graph = linked();
        assert_eq!(
            (graph.node("mixer"), graph.node("mix")),
            (Some(SOURCE), None)
        );
        assert_eq!(graph.channels(SOURCE), 3);
        graph.remove(SOURCE);
        assert_eq!(graph.node("mixer"), None);
    }

    #[test]
    fn a_stream_is_linked_when_every_channel_reaches_the_same_channel() {
        assert!(linked().is_linked(SOURCE, STREAM));
    }

    #[test]
    fn a_stream_with_a_missing_a_crossed_or_a_foreign_link_is_not_linked() {
        let mut missing = linked();
        missing.remove(92);

        let mut crossed = linked();
        crossed.add(90, link(32, 61));
        crossed.add(91, link(33, 62));

        let mut foreign = linked();
        foreign.add(40, port(35, Direction::Output, 0));
        foreign.add(93, link(40, 61));

        let mut narrow = linked();
        narrow.remove(63);

        for (case, graph) in [
            ("missing", missing),
            ("crossed", crossed),
            ("foreign", foreign),
            ("narrow", narrow),
            ("empty", Graph::default()),
        ] {
            assert!(!graph.is_linked(SOURCE, STREAM), "with a {case} graph");
        }
    }

    /// A Sink with two channels, a stream that plays on it, and another program.
    fn played() -> Graph {
        let mut graph = Graph::default();
        for number in 0..2 {
            graph.add(41 + number, port(SOURCE, Direction::Input, number));
            graph.add(61 + number, port(STREAM, Direction::Output, number));
            graph.add(71 + number, port(70, Direction::Output, number));
            graph.add(80 + number, link(61 + number, 41 + number));
            graph.add(90 + number, link(71 + number, 41 + number));
        }
        graph
    }

    #[test]
    fn a_stream_plays_on_a_sink_beside_others() {
        assert_eq!(played().played_channels(SOURCE), 2);
        assert!(played().plays_on(STREAM, SOURCE));
        let mut missing = played();
        missing.remove(81);
        let mut narrow = played();
        narrow.remove(62);
        for (case, graph) in [
            ("missing", missing),
            ("narrow", narrow),
            ("empty", Graph::default()),
        ] {
            assert!(!graph.plays_on(STREAM, SOURCE), "with a {case} graph");
        }
    }

    #[test]
    fn a_monitor_port_and_an_input_are_not_channels_of_a_source() {
        let mut graph = linked();
        graph.add(34, port(SOURCE, Direction::Input, 0));
        graph.add(
            35,
            Object::Port {
                node: SOURCE,
                direction: Direction::Output,
                number: 3,
                monitor: true,
            },
        );
        assert!(graph.is_linked(SOURCE, STREAM));
    }
}
