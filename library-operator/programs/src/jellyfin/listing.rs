//! One page of a list of items, read one item at a time. The memory of a reading doesn't grow with
//! the library.

use std::fmt;
use std::io::{BufReader, Read};

use serde::Deserializer;
use serde::de::{DeserializeSeed, Error, IgnoredAny, MapAccess, SeqAccess, Visitor};

use super::item::Item;

/// What a page says about its place in the list.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Page {
    /// How many items it has.
    pub items: usize,
    /// How many items the whole list has, and 0 where the server doesn't say it.
    pub total: i64,
}

/// Reads one page and gives each item to `each`. A page that stops anywhere before its end is an
/// error. As a short page, it would end the list, and everything after it would be missing.
pub fn read(from: impl Read, each: &mut dyn FnMut(Item)) -> Result<Page, String> {
    let mut reader = serde_json::Deserializer::from_reader(BufReader::new(from));
    reader
        .deserialize_any(Envelope(each))
        .map_err(|error| error.to_string())
}

struct Envelope<'a>(&'a mut dyn FnMut(Item));

impl<'de> Visitor<'de> for Envelope<'_> {
    type Value = Page;

    fn expecting(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("an object with a list of items")
    }

    fn visit_map<A: MapAccess<'de>>(self, mut fields: A) -> Result<Page, A::Error> {
        let mut page = Page::default();
        while let Some(name) = fields.next_key::<String>()? {
            match name.as_str() {
                "Items" => page.items = fields.next_value_seed(Items(&mut *self.0))?,
                "TotalRecordCount" => {
                    page.total = fields.next_value::<Option<i64>>()?.unwrap_or_default()
                }
                _ => drop(fields.next_value::<IgnoredAny>()?),
            }
        }
        Ok(page)
    }
}

struct Items<'a>(&'a mut dyn FnMut(Item));

impl<'de> DeserializeSeed<'de> for Items<'_> {
    type Value = usize;

    fn deserialize<D: Deserializer<'de>>(self, from: D) -> Result<usize, D::Error> {
        from.deserialize_any(self)
    }
}

impl<'de> Visitor<'de> for Items<'_> {
    type Value = usize;

    fn expecting(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("a list of items")
    }

    fn visit_seq<A: SeqAccess<'de>>(self, mut items: A) -> Result<usize, A::Error> {
        let mut count = 0;
        while let Some(item) = items.next_element::<Option<Item>>()? {
            (self.0)(item.unwrap_or_default());
            count += 1;
        }
        Ok(count)
    }

    /// A list without items can be null.
    fn visit_unit<E: Error>(self) -> Result<usize, E> {
        Ok(0)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ids_of(text: &str) -> Result<(Vec<String>, Page), String> {
        let mut ids = Vec::new();
        let page = read(text.as_bytes(), &mut |item| ids.push(item.id))?;
        Ok((ids, page))
    }

    #[test]
    fn a_page_has_its_items_and_the_count_of_the_list() {
        let text = r#"{"StartIndex":{"a":[1]},"Items":[{"Id":"item-1","Overview":"x"},{"Id":"item-2"}],"TotalRecordCount":7}"#;
        let (ids, page) = ids_of(text).unwrap();
        assert_eq!(ids, ["item-1", "item-2"]);
        assert_eq!(page, Page { items: 2, total: 7 });
    }

    #[test]
    fn a_page_can_have_no_items() {
        for text in [
            r#"{"TotalRecordCount":0}"#,
            r#"{"Items":null,"TotalRecordCount":null}"#,
            r#"{"Items":[],"TotalRecordCount":0}"#,
            "{}",
        ] {
            assert_eq!(ids_of(text), Ok((Vec::new(), Page::default())), "{text}");
        }
    }

    #[test]
    fn a_page_that_stops_or_has_another_form_is_an_error() {
        for text in [
            "",
            "[]",
            r#"{"Items""#,
            r#"{"Items":[{"Id":"item-1""#,
            r#"{"Items":[{"Id":"item-1"}"#,
            r#"{"Items":[]"#,
            r#"{"Items":[3]}"#,
            r#"{"Items":"none"}"#,
            r#"{"TotalRecordCount":"many"}"#,
            r#"{"StartIndex":"#,
        ] {
            assert!(ids_of(text).is_err(), "{text}");
        }
    }
}
