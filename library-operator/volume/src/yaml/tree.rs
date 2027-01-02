//! A YAML text as a tree.

use std::borrow::Cow;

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

/// Reads the first document of a text. Without one, it has no node.
pub(crate) fn parse(bytes: &[u8]) -> Result<Option<Node>, Fault> {
    let text = std::str::from_utf8(bytes).map_err(|error| Fault {
        line: 1 + bytes[..error.valid_up_to()]
            .iter()
            .filter(|byte| **byte == b'\n')
            .count(),
        message: "the text is not UTF-8".into(),
    })?;
    let mut events = Events {
        parser: Parser::new_from_str(text.strip_prefix('\u{feff}').unwrap_or(text)),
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

struct Events<'a> {
    parser: Parser<'a, saphyr_parser::StrInput<'a>>,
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
                        (Event::MappingEnd, _) => break Content::Map(map),
                        next => {
                            let name = self.node(next, depth + 1)?;
                            let next = self.next()?;
                            map.push((name, self.node(next, depth + 1)?));
                        }
                    }
                }
            }
            Event::Alias(_) => return Err(fault("an alias (*name) can't be here")),
            _ => return Err(fault("the document ends too early")),
        };
        Ok(Node { line, content })
    }
}

fn named(tag: &Tag) -> String {
    let whole = format!("{}{}", tag.handle, tag.suffix);
    whole
        .strip_prefix("tag:yaml.org,2002:")
        .or_else(|| whole.strip_prefix("!!"))
        .map_or(whole.clone(), str::to_owned)
}

impl Node {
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
        scalar::binary(text).ok_or_else(|| Fault::at(self, "the !!binary text is not UTF-8"))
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
