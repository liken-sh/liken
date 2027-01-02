//! An edit changes its own elements and no other byte, and a document with no
//! safe place for it is refused.

use nfo::*;

fn texts(texts: &[&str]) -> Vec<String> {
    texts.iter().map(|text| (*text).to_owned()).collect()
}

fn shown(document: Result<Vec<u8>, Error>) -> String {
    String::from_utf8(document.unwrap()).unwrap()
}

#[test]
fn a_group_goes_where_its_first_element_stood() {
    let document = "\u{feff}<movie>\r\n  <!-- mine -->\r\n  <plot>Old</plot>\r\n  <x a=b/>\r\n  <genre>War</genre>\r\n</movie>\r\n";
    let elements = texts(&["<plot>New</plot>", "<genre>Drama</genre>"]);

    let edited = edit_group(document.as_bytes(), &Fact::Overview.group(), &elements);

    assert_eq!(
        shown(edited),
        "\u{feff}<movie>\r\n  <!-- mine -->\r\n  <plot>New</plot>\n  <genre>Drama</genre>\r\n  <x a=b/>\r\n</movie>\r\n"
    );
}

// Beside another rating, the first line has the indent of the `ratings` element.
// The bytes are the same as in every library that was written before.
#[test]
fn a_rating_goes_in_beside_those_of_the_other_sites() {
    let rating = [rating_element(Site::Imdb, 7.1, 1200)];
    let imdb = "<rating name=\"imdb\" max=\"10\">\n      <value>7.1</value>\n      <votes>1200</votes>\n    </rating>";
    for (document, expected) in [
        (
            "<movie>\n  <ratings>\n    <rating name=\"audience\"/>\n  </ratings>\n</movie>\n",
            format!(
                "<movie>\n  <ratings>\n    <rating name=\"audience\"/>\n  {imdb}\n  </ratings>\n</movie>\n"
            ),
        ),
        (
            "<movie>\n  <ratings/>\n</movie>\n",
            format!("<movie>\n  <ratings>\n    {imdb}\n  </ratings>\n</movie>\n"),
        ),
        (
            "<movie>\n  <title>A</title>\n</movie>\n",
            format!(
                "<movie>\n  <title>A</title>\n  <ratings>\n    {imdb}\n  </ratings>\n</movie>\n"
            ),
        ),
    ] {
        let edited = edit_group(
            document.as_bytes(),
            &Fact::Rating(Site::Imdb).group(),
            &rating,
        );
        assert_eq!(shown(edited), expected);
    }
}

#[test]
fn a_hash_follows_its_own_elements_alone() {
    let group = Fact::Certification.group();
    let before = b"<movie><mpaa>PG</mpaa><plot>Old</plot></movie>";
    let hash = group_hash(before, &group).unwrap();
    assert!(hash.is_some());

    let other = edit_group(
        before,
        &Fact::Overview.group(),
        &texts(&["<plot>New</plot>"]),
    )
    .unwrap();
    assert_eq!(group_hash(&other, &group).unwrap(), hash);

    let own = edit_group(before, &group, &texts(&["<mpaa>R</mpaa>"])).unwrap();
    assert_ne!(group_hash(&own, &group).unwrap(), hash);
}

#[test]
fn tags_go_in_and_out_one_at_a_time() {
    for (document, add, drop, expected) in [
        (
            "<movie>\n  <tag>Favorite</tag>\n  <year>1988</year>\n</movie>\n",
            texts(&["heist", "cat & mouse"]),
            vec![],
            "<movie>\n  <tag>Favorite</tag>\n  <tag>heist</tag>\n  <tag>cat &amp; mouse</tag>\n  <year>1988</year>\n</movie>\n",
        ),
        (
            "<movie>\n  <tag>Heist</tag>\n  <tag>heist</tag>\n  <tag>heist</tag>\n</movie>\n",
            vec![],
            texts(&["heist"]),
            "<movie>\n  <tag>Heist</tag>\n  <tag>heist</tag>\n</movie>\n",
        ),
        (
            "<movie>\n  <set>\n    <tag>heist</tag>\n  </set>\n</movie>\n",
            vec![],
            texts(&["heist"]),
            "<movie>\n  <set>\n    <tag>heist</tag>\n  </set>\n</movie>\n",
        ),
    ] {
        assert_eq!(shown(edit_tags(document.as_bytes(), &add, &drop)), expected);
    }
}

#[test]
fn a_tag_that_does_not_read_back_is_refused() {
    let document = b"<movie><title>A</title></movie>";
    assert!(edit_tags(document, &texts(&["a\u{1}b"]), &[]).is_err());
    assert_eq!(
        edit_tags(document, &texts(&[" heist "]), &[]),
        Err(Error::TagsNotReadBack)
    );
}

#[test]
fn an_edit_outside_of_the_root_is_refused() {
    for document in [
        "<movie/>\n",
        "<movie>\n  <title>Tower Nine</title>\n  <year>1988\n</movie>\n",
        "<movie>\n  <title>Tower Nine</titel>\n  <year>1988</year>\n</movie>\n",
        "<movie>\n  <plot>A detective\n  <tag>Favorite\n  <ratings><rating>\n  <year>1988</year>\n</movie>\n",
        "<movie/>\n<movie>\n  <title>Tower Nine</title>\n</movie>\n",
        "<?xml version=\"1.0\"?>\n",
        "this is not xml <<<",
    ] {
        let document = document.as_bytes();
        let plot = "<plot>A detective is trapped.</plot>";
        let below = Group {
            parent: Some("ratings"),
            owned: vec![Element::named("rating")],
        };
        assert!(edit_element(document, &Element::named("plot"), plot).is_err());
        assert!(edit_group(document, &Fact::Overview.group(), &texts(&[plot])).is_err());
        assert!(edit_group(document, &below, &texts(&["<rating/>"])).is_err());
        assert!(edit_tags(document, &texts(&["heist"]), &[]).is_err());
    }
}

#[test]
fn a_fact_has_one_name() {
    for fact in Fact::ALL {
        assert_eq!(Fact::named(fact.name()), Some(fact));
    }
    assert_eq!(Fact::named("poster"), None);
}

#[test]
fn an_error_says_what_is_wrong() {
    for (document, message) in [
        ("", "the document has no root element"),
        (
            "<movie>\n<title>",
            "XML syntax error on line 2: unexpected EOF",
        ),
        (
            "<?xml version=\"1.1\"?><movie/>",
            "the document declares XML version \"1.1\", and only version 1.0 can be read",
        ),
        (
            "<?xml encoding=\"latin1\"?><movie/>",
            "the document declares the encoding \"latin1\", and only UTF-8 can be read",
        ),
        (
            "<tvshow/>",
            "expected element type <movie> but have <tvshow>",
        ),
        (
            "<movie><year>1936?</year></movie>",
            "year is \"1936?\", and it must be a whole number",
        ),
    ] {
        let error = read_movie(document.as_bytes()).unwrap_err();
        assert_eq!(error.to_string(), message);
    }
}
