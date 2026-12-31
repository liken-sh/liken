//! What a client knows of PipeWire's graph: the nodes, their ports, and
//! the links between them.
//!
//! WirePlumber links each stream to its device. The client checks each link,
//! because a port without one delivers silence, and a wrong one hears another
//! instrument or plays on another output.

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

    /// The number of channels that a node has in this direction.
    pub fn channels(&self, node: u32, direction: Direction) -> u32 {
        self.ports(node, direction).len() as u32
    }

    /// Whether each channel of `stream` is linked to the same channel of
    /// `sink`, wherever else the stream has links.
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

    /// Whether each channel of the node `from` is linked to the same channel
    /// of `to`, and nothing else is linked to `stream`, which is one of the
    /// two. Another program may have links to the other one.
    pub fn is_linked(&self, from: u32, to: u32, stream: u32) -> bool {
        let outputs = self.ports(from, Direction::Output);
        let inputs = self.ports(to, Direction::Input);
        let mut want: Vec<(u32, u32)> = outputs.iter().copied().zip(inputs.clone()).collect();
        let mut have: Vec<(u32, u32)> = self
            .objects
            .values()
            .filter_map(|object| match object {
                Object::Link { output, input }
                    if (stream == from && outputs.contains(output))
                        || (stream == to && inputs.contains(input)) =>
                {
                    Some((*output, *input))
                }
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

    const FROM: u32 = 30;
    const TO: u32 = 60;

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

    /// Two nodes with three channels each. The ids of the ports aren't in
    /// the order of the channels.
    fn linked() -> Graph {
        let mut graph = Graph::default();
        let name = |name: &str| Object::Node { name: name.into() };
        graph.add(FROM, name("mixer"));
        graph.add(TO, name("splitter"));
        for (id, number) in [(33, 0), (32, 1), (31, 2)] {
            graph.add(id, port(FROM, Direction::Output, number));
        }
        for number in 0..3 {
            graph.add(61 + number, port(TO, Direction::Input, number));
        }
        graph.add(90, link(33, 61));
        graph.add(91, link(32, 62));
        graph.add(92, link(31, 63));
        graph
    }

    #[test]
    fn a_node_is_found_by_its_name_until_it_is_removed() {
        let mut graph = linked();
        assert_eq!((graph.node("mixer"), graph.node("mix")), (Some(FROM), None));
        assert_eq!(graph.channels(FROM, Direction::Output), 3);
        assert_eq!(graph.channels(FROM, Direction::Input), 0);
        graph.remove(FROM);
        assert_eq!(graph.node("mixer"), None);
    }

    #[test]
    fn a_stream_is_linked_when_every_channel_reaches_the_same_channel() {
        assert!(linked().is_linked(FROM, TO, FROM));
        assert!(linked().is_linked(FROM, TO, TO));
    }

    #[test]
    fn another_program_may_only_have_links_to_the_node_and_not_to_the_stream() {
        let mut graph = linked();
        graph.add(40, port(35, Direction::Output, 0));
        graph.add(93, link(40, 61));
        assert!(!graph.is_linked(FROM, TO, TO));
        assert!(graph.is_linked(FROM, TO, FROM));
    }

    #[test]
    fn a_missing_a_crossed_or_a_narrow_link_is_not_enough() {
        let mut missing = linked();
        missing.remove(92);

        let mut crossed = linked();
        crossed.add(90, link(32, 61));
        crossed.add(91, link(33, 62));

        let mut narrow = linked();
        narrow.remove(63);

        for (case, graph) in [
            ("missing", missing),
            ("crossed", crossed),
            ("narrow", narrow),
            ("empty", Graph::default()),
        ] {
            assert!(!graph.is_linked(FROM, TO, TO), "with a {case} graph");
        }
    }

    #[test]
    fn a_stream_plays_on_a_sink_beside_other_links_of_both() {
        let mut graph = linked();
        graph.add(40, port(35, Direction::Output, 0));
        graph.add(41, port(35, Direction::Input, 0));
        graph.add(93, link(40, 61));
        graph.add(94, link(33, 41));
        assert!(graph.plays_on(FROM, TO));
        let mut missing = linked();
        missing.remove(92);
        let mut narrow = linked();
        narrow.remove(63);
        for (case, graph) in [
            ("missing", missing),
            ("narrow", narrow),
            ("empty", Graph::default()),
        ] {
            assert!(!graph.plays_on(FROM, TO), "with a {case} graph");
        }
    }

    #[test]
    fn a_monitor_port_is_not_a_channel() {
        let mut graph = linked();
        graph.add(
            35,
            Object::Port {
                node: FROM,
                direction: Direction::Output,
                number: 3,
                monitor: true,
            },
        );
        assert!(graph.is_linked(FROM, TO, TO));
    }
}
