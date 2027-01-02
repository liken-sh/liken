//! A YAML text as a tree.

use std::borrow::Cow;
use std::collections::BTreeMap;

use saphyr_parser::{Event, Parser, ScalarStyle, Tag};

use super::{Fault, Plain, scalar};

/// One value of a text, and the line it starts at.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Node {
    pub line: usize,
    pub content: Content,
}

#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Content {
    /// The tag is the part after `!!`, or the whole of any other tag.
    Scalar {
        text: String,
        quoted: bool,
        tag: Option<String>,
    },
    List(Vec<Node>),
    Map(Vec<(Node, Node)>),
}

// How deep the values of a file can be in each other. A ledger has 6.
const DEEPEST: usize = 64;

// The most values of a file whose anchors stand for values. An alias of a list
// of aliases makes a small file a very large one.
const MOST: usize = 100_000;

/// Reads the first document of a text. Without one, it has no node. An alias is
/// a mistake, because the writer would put its value in its place.
pub(crate) fn parse(bytes: &[u8]) -> Result<Option<Node>, Fault> {
    first_document(bytes, None)
}

/// Reads the first document of a text that is never written again. The value of
/// an anchor stands in the place of each alias, and of each merge (`<<`).
pub(crate) fn parse_with_aliases(bytes: &[u8]) -> Result<Option<Node>, Fault> {
    first_document(bytes, Some(Anchors::default()))
}

fn first_document(bytes: &[u8], anchors: Option<Anchors>) -> Result<Option<Node>, Fault> {
    let text = std::str::from_utf8(bytes).map_err(|error| Fault {
        line: 1 + bytes[..error.valid_up_to()]
            .iter()
            .filter(|byte| **byte == b'\n')
            .count(),
        message: "the text is not UTF-8".into(),
    })?;
    let text = text.strip_prefix('\u{feff}').unwrap_or(text);
    if let Some(at) = text.find(|c| !is_printable(c)) {
        return Err(Fault {
            line: 1 + text[..at].matches('\n').count(),
            message: "it has a control character".into(),
        });
    }
    let mut events = Events {
        parser: Parser::new_from_str(text),
        anchors,
    };
    loop {
        match events.next()? {
            (Event::StreamEnd, _) => return Ok(None),
            (Event::DocumentStart(_), _) => break,
            _ => {}
        }
    }
    let first = events.next()?;
    let node = events.node(first, 0)?;
    // The rest of the document has to be sound too.
    events.next()?;
    Ok(Some(node))
}

/// Whether YAML lets a character be in a text. The parser takes the others too.
fn is_printable(c: char) -> bool {
    let is_allowed = matches!(c, '\t' | '\n' | '\r' | ' '..='~' | '\u{85}' | '\u{a0}'..='\u{fffd}' | '\u{10000}'..);
    is_allowed && c != '\u{feff}'
}

/// The values that have a name in the text, and how many values the aliases added.
#[derive(Default)]
struct Anchors {
    nodes: BTreeMap<usize, Node>,
    added: usize,
}

impl Anchors {
    fn alias(&mut self, anchor: usize, line: usize) -> Result<Content, Fault> {
        let fault = |message: &str| Fault {
            line,
            message: message.into(),
        };
        let node = self
            .nodes
            .get(&anchor)
            .ok_or_else(|| fault("the alias is in its own value"))?;
        self.added += node.size();
        if self.added > MOST {
            return Err(fault("the aliases stand for too many values"));
        }
        Ok(node.content.clone())
    }
}

struct Events<'a> {
    parser: Parser<'a, saphyr_parser::StrInput<'a>>,
    // None where an alias can't be.
    anchors: Option<Anchors>,
}

impl<'a> Events<'a> {
    fn next(&mut self) -> Result<(Event<'a>, usize), Fault> {
        match self.parser.next_event() {
            Some(Ok((event, span))) => Ok((event, span.start.line())),
            Some(Err(error)) => Err(Fault {
                line: error.marker().line(),
                message: error.info().to_owned(),
            }),
            None => Ok((Event::StreamEnd, 0)),
        }
    }

    fn node(&mut self, (event, line): (Event<'a>, usize), depth: usize) -> Result<Node, Fault> {
        let fault = |message: &str| Fault {
            line,
            message: message.into(),
        };
        if depth > DEEPEST {
            return Err(fault("the values are too deep in each other"));
        }
        let anchor = match event {
            Event::Scalar(_, _, anchor, _)
            | Event::SequenceStart(anchor, _)
            | Event::MappingStart(anchor, _) => anchor,
            _ => 0,
        };
        let content = match event {
            Event::Scalar(text, style, _, tag) => Content::Scalar {
                text: text.into_owned(),
                quoted: style != ScalarStyle::Plain,
                tag: tag.as_deref().map(named),
            },
            Event::SequenceStart(..) => {
                let mut list = Vec::new();
                loop {
                    match self.next()? {
                        (Event::SequenceEnd, _) => break Content::List(list),
                        next => list.push(self.node(next, depth + 1)?),
                    }
                }
            }
            Event::MappingStart(..) => {
                let mut map = Vec::new();
                loop {
                    match self.next()? {
                        (Event::MappingEnd, _) if self.anchors.is_some() => {
                            break Content::Map(merged(map)?);
                        }
                        (Event::MappingEnd, _) => break Content::Map(map),
                        next => {
                            let name = self.node(next, depth + 1)?;
                            let next = self.next()?;
                            map.push((name, self.node(next, depth + 1)?));
                        }
                    }
                }
            }
            Event::Alias(anchor) => match &mut self.anchors {
                Some(anchors) => anchors.alias(anchor, line)?,
                None => return Err(fault("an alias (*name) can't be here")),
            },
            _ => return Err(fault("the document ends too early")),
        };
        let node = Node { line, content };
        if let Some(anchors) = self.anchors.as_mut().filter(|_| anchor > 0) {
            anchors.nodes.insert(anchor, node.clone());
        }
        Ok(node)
    }
}

/// The pairs of a map with those that its merges add. A name of the map itself
/// stays, and of two merged maps the first one wins.
fn merged(pairs: Vec<(Node, Node)>) -> Result<Vec<(Node, Node)>, Fault> {
    let (merges, mut own): (Vec<_>, Vec<_>) =
        pairs.into_iter().partition(|(name, _)| name.is_merge());
    for (name, value) in merges {
        let maps = match value.content {
            Content::List(maps) => maps,
            _ => vec![value],
        };
        for map in maps {
            let Content::Map(added) = map.content else {
                return Err(Fault::at(
                    &name,
                    "a merge (<<) takes a map or a list of maps",
                ));
            };
            for (name, value) in added {
                if own.iter().all(|(held, _)| held.content != name.content) {
                    own.push((name, value));
                }
            }
        }
    }
    Ok(own)
}

fn named(tag: &Tag) -> String {
    let whole = format!("{}{}", tag.handle, tag.suffix);
    whole
        .strip_prefix("tag:yaml.org,2002:")
        .or_else(|| whole.strip_prefix("!!"))
        .map_or(whole.clone(), str::to_owned)
}

impl Node {
    fn is_merge(&self) -> bool {
        matches!(&self.content, Content::Scalar { text, quoted: false, tag: None } if text == "<<")
    }

    /// How many values it has, with itself.
    fn size(&self) -> usize {
        1 + match &self.content {
            Content::Scalar { .. } => 0,
            Content::List(list) => list.iter().map(Self::size).sum(),
            Content::Map(map) => map
                .iter()
                .map(|(name, value)| name.size() + value.size())
                .sum(),
        }
    }

    /// The type that a scalar without quotes has.
    pub(crate) fn plain(&self) -> Result<Plain, Fault> {
        let Content::Scalar { text, quoted, tag } = &self.content else {
            return Ok(Plain::None);
        };
        match tag.as_deref() {
            None if *quoted => Ok(Plain::Text),
            None => Ok(scalar::resolve(text)),
            Some(tag @ ("int" | "float" | "bool" | "null" | "timestamp")) => {
                let plain = scalar::resolve(text);
                let float = match plain {
                    #[expect(clippy::cast_precision_loss, reason = "the tag asks for it")]
                    Plain::Int(value) if tag == "float" => Plain::Float(value as f64),
                    _ => plain,
                };
                if float.tag() != tag {
                    return Err(Fault::at(self, format!("{text:?} is no !!{tag}")));
                }
                Ok(float)
            }
            Some(_) => Ok(Plain::Text),
        }
    }

    pub(crate) fn is_null(&self) -> Result<bool, Fault> {
        Ok(matches!(self.plain()?, Plain::Null))
    }

    /// The text of a scalar. A number or a date is text as it is written.
    pub(crate) fn text(&self) -> Result<String, Fault> {
        let Content::Scalar { text, tag, .. } = &self.content else {
            return Err(Fault::wanted(self, "a text"));
        };
        if tag.as_deref() != Some("binary") {
            return Ok(text.clone());
        }
        scalar::binary(text).ok_or_else(|| Fault::at(self, "the !!binary text is not in base 64"))
    }

    /// The fields of a map. The same name twice is a mistake, because one of the
    /// two values would be lost.
    pub(crate) fn fields(&self) -> Result<Vec<(String, &Node)>, Fault> {
        let Content::Map(pairs) = &self.content else {
            return Err(Fault::wanted(self, "a map of fields"));
        };
        let mut fields: Vec<(String, &Node)> = Vec::with_capacity(pairs.len());
        for (name_node, node) in pairs {
            if name_node.is_null()? {
                continue;
            }
            let name = name_node.text()?;
            if matches!(&name_node.content, Content::Scalar { quoted: false, .. }) && name == "<<" {
                return Err(Fault::at(name_node, "a merge (<<) can't be here"));
            }
            if fields.iter().any(|(held, _)| *held == name) {
                return Err(Fault::at(
                    name_node,
                    format!("the field {name:?} is there twice"),
                ));
            }
            fields.push((name, node));
        }
        Ok(fields)
    }

    pub(crate) fn describe(&self) -> Cow<'static, str> {
        match &self.content {
            Content::Scalar { text, .. } => {
                let start: String = text.chars().take(40).collect();
                format!("{start:?}").into()
            }
            Content::List(_) => "a list".into(),
            Content::Map(_) => "a map".into(),
        }
    }
}
