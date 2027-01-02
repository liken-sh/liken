//! The `tag` elements. Several writers share them, so an edit here puts in and
//! takes out single tags and leaves the others.

use crate::edit::{block, child_indent, insert, last_line, space_before, splice, without};
use crate::elements::text_element;
use crate::error::Error;
use crate::facts::{Element, Group};
use crate::fields::text;
use crate::places::{Count, Places, places};
use crate::tokens::{Token, Tokens};

/// The text of every tag, in the order of the document.
pub fn tags(document: &[u8]) -> Result<Vec<String>, Error> {
    Ok(read(document)?.0)
}

/// Puts in the tags of `add` after the last tag, or before the end tag of the
/// root element where the document has none. For each name in `drop`, one tag
/// with exactly that spelling goes out, with the white space before it.
pub fn edit_tags(document: &[u8], add: &[String], drop: &[String]) -> Result<Vec<u8>, Error> {
    let (tags, places) = read(document)?;
    let mut gone = vec![false; tags.len()];
    for name in drop {
        if let Some(at) = (0..tags.len()).find(|at| !gone[*at] && tags[*at] == *name) {
            gone[at] = true;
        }
    }
    let mut edited = match add {
        [] => document.to_vec(),
        _ => insert_tags(document, &places, add)?,
    };
    // From the last one, so the places of the others stay right.
    for (element, _) in places
        .owned
        .iter()
        .zip(&gone)
        .rev()
        .filter(|(_, gone)| **gone)
    {
        edited = without(&edited, element.start, element.end);
    }
    let held = tags.into_iter().zip(&gone).filter(|(_, gone)| !**gone);
    let meant = held.map(|(tag, _)| tag).chain(add.iter().cloned());
    check(document, &edited, meant.collect())?;
    Ok(edited)
}

fn read(document: &[u8]) -> Result<(Vec<String>, Places), Error> {
    let group = Group {
        parent: None,
        owned: vec![Element::named("tag")],
    };
    let places = places(document, &group, Count::All)?;
    let tags = places
        .owned
        .iter()
        .map(|tag| tag_text(&document[tag.clone()]));
    Ok((tags.collect::<Result<_, _>>()?, places))
}

fn tag_text(element: &[u8]) -> Result<String, Error> {
    let mut tokens = Tokens::new(element);
    while !matches!(tokens.next()?, Some(Token::Start(_)) | None) {}
    Ok(text(&mut tokens)?.trim().to_owned())
}

fn insert_tags(document: &[u8], places: &Places, add: &[String]) -> Result<Vec<u8>, Error> {
    let elements: Vec<_> = add.iter().map(|name| text_element("tag", name)).collect();
    if let Some(last) = places.owned.last() {
        let indent = last_line(space_before(document, last.start));
        let lines = [b"\n", indent, &block(&elements, indent)].concat();
        return Ok(splice(document, last.end, last.end, &lines));
    }
    let indent = child_indent(document, places.first_child);
    insert(document, places, &block(&elements, &indent))
}

// Reads the edited document back. A title is asked about again and again, so an
// edit that no reader sees would be made again each time. The document has to
// hold the tags that were meant, and without its tags it has to be the document
// from before without its own.
fn check(before: &[u8], after: &[u8], mut meant: Vec<String>) -> Result<(), Error> {
    let (mut tags, after_places) = read(after)?;
    tags.sort();
    meant.sort();
    if tags != meant {
        return Err(Error::TagsNotReadBack);
    }
    let (_, before_places) = read(before)?;
    if without_tags(before, &before_places) != without_tags(after, &after_places) {
        return Err(Error::MoreThanTags);
    }
    Ok(())
}

fn without_tags(document: &[u8], places: &Places) -> Vec<u8> {
    let mut document = document.to_vec();
    for tag in places.owned.iter().rev() {
        document = without(&document, tag.start, tag.end);
    }
    document
}
