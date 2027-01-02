//! Where an edit can take place in a document, in one pass over it.

use std::ops::Range;

use crate::error::Error;
use crate::facts::{Element, Group};
use crate::tokens::{Start, Token, Tokens};

#[derive(Default)]
pub(crate) struct Places {
    /// Every element of the group.
    pub owned: Vec<Range<usize>>,
    /// The start of the end tag of the group's parent.
    pub parent_end: Option<usize>,
    /// The start of the parent, and of its first child.
    pub parent_start: Option<usize>,
    pub parent_first: Option<usize>,
    /// The end of a parent that closes itself, such as `<ratings/>`.
    pub parent_closed: Option<usize>,
    /// The start of the end tag of the root element.
    pub root_end: Option<usize>,
    /// The start of the root's first child.
    pub first_child: Option<usize>,
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub(crate) enum Count {
    First,
    All,
}

/// Finds the elements of a group. With `Count::First`, only the first one is
/// taken, and a broken one after it doesn't matter.
pub(crate) fn places(document: &[u8], group: &Group, count: Count) -> Result<Places, Error> {
    let mut places = Places::default();
    let mut tokens = Tokens::new(document);
    let level = if group.parent.is_some() { 3 } else { 2 };
    let mut depth = 0;
    let mut in_parent = false;
    let mut root_read = false;
    loop {
        let before = tokens.place();
        match tokens.next()? {
            None => return Ok(places),
            Some(Token::Start(start)) => {
                depth += 1;
                if depth == 2 {
                    places.first_child.get_or_insert(before);
                    if places.parent_start.is_none() && group.parent == Some(start.name.local) {
                        in_parent = true;
                        places.parent_start = Some(before);
                    }
                }
                if depth == 3 && in_parent {
                    places.parent_first.get_or_insert(before);
                }
                if depth != level
                    || group.parent.is_some() && !in_parent
                    || count == Count::First && !places.owned.is_empty()
                    || !group.owned.iter().any(|element| element.is(&start))
                {
                    continue;
                }
                tokens.skip()?;
                depth -= 1;
                let element = before..tokens.place();
                if !ends_itself(&document[element.clone()], start.name.local) {
                    return Err(Error::NoEndTag(start.name.local.to_owned()));
                }
                places.owned.push(element);
            }
            Some(Token::End) => {
                depth -= 1;
                if depth == 1 && in_parent {
                    in_parent = false;
                    places.parent_end = end_tag(document, before);
                    if places.parent_end.is_none() {
                        if !document[..before].ends_with(b"/>") {
                            let parent = group.parent.unwrap_or_default();
                            return Err(Error::ChildWithoutEndTag(parent.to_owned()));
                        }
                        places.parent_closed = Some(before);
                    }
                }
                if depth == 0 && !root_read {
                    root_read = true;
                    places.root_end = end_tag(document, before);
                }
            }
            Some(_) => {}
        }
    }
}

impl Element {
    fn is(&self, start: &Start) -> bool {
        start.name.local == self.name
            && self.attribute.as_ref().is_none_or(|(name, value)| {
                let mut held = start.attributes.iter();
                held.any(|(held, text)| held.local == *name && text == value)
            })
    }
}

// The place, where an end tag stands there. The end of an element that closes
// itself, or whose child has no end tag, is after the element, and text there
// would be outside of it.
fn end_tag(document: &[u8], at: usize) -> Option<usize> {
    document[at..].starts_with(b"</").then_some(at)
}

// Whether an element ends with a tag of its own. One that has none ends at the
// end tag of the element around it, so it reaches over everything that
// follows, and an edit would delete that.
fn ends_itself(element: &[u8], name: &str) -> bool {
    let tag = element.iter().rposition(|byte| *byte == b'<');
    let tag = &element[tag.map_or(0, |at| at + 1)..];
    element.ends_with(b"/>")
        || tag
            .windows(name.len())
            .any(|window| window == name.as_bytes())
}
