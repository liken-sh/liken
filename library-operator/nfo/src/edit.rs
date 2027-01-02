//! The edit of one element or of the group that one fact owns. Every other
//! byte of the document stays. The document is never written from what was
//! read, because that would lose each element that this crate doesn't know.

use sha2::{Digest, Sha256};

use crate::error::Error;
use crate::facts::{Element, Group};
use crate::places::{Count, Places, places};
use crate::tokens::{Token, Tokens};

/// Puts one element in the place of the first one of its kind, or before the
/// end tag of the root element where the document has none.
pub fn edit_element(
    document: &[u8],
    element: &Element,
    replacement: &str,
) -> Result<Vec<u8>, Error> {
    let group = Group {
        parent: None,
        owned: vec![element.clone()],
    };
    let places = places(document, &group, Count::First)?;
    match places.owned.first() {
        Some(held) => Ok(splice(
            document,
            held.start,
            held.end,
            replacement.as_bytes(),
        )),
        None => insert(document, &places, replacement.as_bytes()),
    }
}

/// Whether the document has an element to edit. An empty file has none, and
/// neither has a declaration alone. A broken document counts as having one, so
/// the edit itself says what is wrong and nobody writes over the file.
pub fn has_root_element(document: &[u8]) -> bool {
    let mut tokens = Tokens::new(document);
    loop {
        match tokens.next() {
            Ok(None) => return false,
            Ok(Some(Token::Start(_))) | Err(_) => return true,
            Ok(Some(_)) => {}
        }
    }
}

/// Puts the elements where the first one of the group stood, and takes the
/// others of the group out. Where the document has none of them, they go before
/// the end tag of the root element or of the group's parent. That parent is
/// made where the document has none.
pub fn edit_group(document: &[u8], group: &Group, elements: &[String]) -> Result<Vec<u8>, Error> {
    let places = places(document, group, Count::All)?;
    if !places.owned.is_empty() {
        return Ok(replace(document, &places, elements));
    }
    if let Some(parent) = group.parent {
        if let Some(end) = places.parent_end {
            return Ok(insert_below(document, &places, end, elements));
        }
        if let Some(end) = places.parent_closed {
            let tags = format!("></{parent}>");
            let opened = splice(document, end - "/>".len(), end, tags.as_bytes());
            return edit_group(&opened, group, elements);
        }
    }
    let indent = child_indent(document, places.first_child);
    let mut lines = block(elements, &indent);
    if let Some(parent) = group.parent {
        lines = wrap(parent, &lines, &indent);
    }
    insert(document, &places, &lines)
}

/// The hash of the group's elements as the document has them, or none where it
/// has none of them. A ledger keeps it, so the next run knows whether another
/// writer changed the group.
pub fn group_hash(document: &[u8], group: &Group) -> Result<Option<String>, Error> {
    let places = places(document, group, Count::All)?;
    if places.owned.is_empty() {
        return Ok(None);
    }
    let mut hash = Sha256::new();
    for (at, element) in places.owned.into_iter().enumerate() {
        if at > 0 {
            hash.update(b"\n");
        }
        hash.update(&document[element]);
    }
    let digits = hash.finalize();
    Ok(Some(
        digits.iter().map(|byte| format!("{byte:02x}")).collect(),
    ))
}

// The elements stand where the first one of the group stood, because a person
// or another program chose that place. The white space before each of the
// others goes with it, so no empty line stays.
fn replace(document: &[u8], places: &Places, elements: &[String]) -> Vec<u8> {
    let first = &places.owned[0];
    let mut edited = document.to_vec();
    for element in places.owned[1..].iter().rev() {
        edited = without(&edited, element.start, element.end);
    }
    let indent = last_line(space_before(document, first.start));
    splice(&edited, first.start, first.end, &block(elements, indent))
}

// Before the end tag of the parent, as far in as its other children.
fn insert_below(document: &[u8], places: &Places, end: usize, elements: &[String]) -> Vec<u8> {
    let parent_indent = child_indent(document, places.parent_start);
    let indent = match places.parent_first {
        Some(first) => child_indent(document, Some(first)),
        None => deeper(&parent_indent),
    };
    let lines = block(elements, &indent);
    let lead = space_before(document, end);
    let inserted = match lead.is_empty() {
        true => [b"\n", &indent[..], &lines, b"\n", &parent_indent].concat(),
        false => [&lines, lead].concat(),
    };
    splice(document, end, end, &inserted)
}

/// Puts a new child before the end tag of the root element. It is as far in as
/// the first child. The white space before the end tag comes again after it.
pub(crate) fn insert(document: &[u8], places: &Places, element: &[u8]) -> Result<Vec<u8>, Error> {
    let end = places.root_end.ok_or(Error::NoPlace)?;
    let lead = space_before(document, end);
    let inserted = match places.first_child {
        Some(first) if last_line(lead).is_empty() => {
            let indent = last_line(space_before(document, first));
            let margin = element
                .iter()
                .take_while(|byte| matches!(byte, b' ' | b'\t'))
                .count();
            [indent, &element[margin..], lead].concat()
        }
        _ => [element, lead].concat(),
    };
    Ok(splice(document, end, end, &inserted))
}

/// The document with other bytes in one place of it.
pub(crate) fn splice(document: &[u8], start: usize, end: usize, replacement: &[u8]) -> Vec<u8> {
    [&document[..start], replacement, &document[end..]].concat()
}

/// The document without one element and without the white space before it.
pub(crate) fn without(document: &[u8], start: usize, end: usize) -> Vec<u8> {
    let lead = space_before(document, start).len();
    splice(document, start - lead, end, b"")
}

/// The white space that ends at this place.
pub(crate) fn space_before(document: &[u8], at: usize) -> &[u8] {
    let before = &document[..at];
    let text = before
        .iter()
        .rposition(|byte| !matches!(byte, b' ' | b'\t' | b'\n' | b'\r'));
    &before[text.map_or(0, |last| last + 1)..]
}

/// What follows the last line break. The empty lines above it are not a part
/// of the indent.
pub(crate) fn last_line(space: &[u8]) -> &[u8] {
    let line_break = space.iter().rposition(|byte| *byte == b'\n');
    &space[line_break.map_or(0, |at| at + 1)..]
}

/// The indent of the child that starts at this place.
pub(crate) fn child_indent(document: &[u8], child: Option<usize>) -> Vec<u8> {
    match child {
        Some(at) => last_line(space_before(document, at)).to_vec(),
        None => b"  ".to_vec(),
    }
}

/// The elements on lines of their own, with every line after the first as far
/// in as the indent says.
pub(crate) fn block(elements: &[String], indent: &[u8]) -> Vec<u8> {
    let separator = [b"\n", indent].concat();
    let text = elements.join("\n");
    text.as_bytes()
        .split(|byte| *byte == b'\n')
        .collect::<Vec<_>>()
        .join(&separator[..])
}

fn deeper(indent: &[u8]) -> Vec<u8> {
    [indent, b"  "].concat()
}

// The elements inside of a new parent, one step further in. A line that the
// indent doesn't start stays where it is.
fn wrap(parent: &str, lines: &[u8], indent: &[u8]) -> Vec<u8> {
    let inner = deeper(indent);
    let lines: Vec<Vec<u8>> = lines
        .split(|byte| *byte == b'\n')
        .enumerate()
        .map(|(at, line)| match line.strip_prefix(indent) {
            Some(rest) if at > 0 => [&inner, rest].concat(),
            _ => line.to_vec(),
        })
        .collect();
    let (open, close) = (format!("<{parent}>\n"), format!("</{parent}>"));
    let lines = lines.join(&b'\n');
    [
        open.as_bytes(),
        &inner,
        &lines,
        b"\n",
        indent,
        close.as_bytes(),
    ]
    .concat()
}
