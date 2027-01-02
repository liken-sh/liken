//! Why a document is refused. The caller leaves the file as it is.

use std::fmt;

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Error {
    /// The document has no element: it is empty, or it is a declaration alone.
    NoRoot,
    /// The document is broken at this line.
    Syntax { line: usize, message: String },
    /// The document declares a version of XML other than 1.0.
    Version(String),
    /// The document declares an encoding other than UTF-8.
    Encoding(String),
    /// The document is of another kind, such as a series in place of a film.
    Root {
        expected: &'static str,
        found: String,
    },
    /// An element or an attribute holds something else than it has to.
    Value {
        name: &'static str,
        text: String,
        expected: &'static str,
    },
    /// The document has no place for a new element.
    NoPlace,
    /// The element that an edit would replace has no end tag of its own.
    NoEndTag(String),
    /// A child of the element that holds the group has no end tag.
    ChildWithoutEndTag(String),
    /// The tags of the edited document are not the ones that were meant.
    TagsNotReadBack,
    /// The edit would change more than the tags.
    MoreThanTags,
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::NoRoot => write!(f, "the document has no root element"),
            Error::Syntax { line, message } => {
                write!(f, "XML syntax error on line {line}: {message}")
            }
            Error::Version(version) => write!(
                f,
                "the document declares XML version {version:?}, and only version 1.0 can be read"
            ),
            Error::Encoding(encoding) => write!(
                f,
                "the document declares the encoding {encoding:?}, and only UTF-8 can be read"
            ),
            Error::Root { expected, found } => {
                write!(f, "expected element type <{expected}> but have <{found}>")
            }
            Error::Value {
                name,
                text,
                expected,
            } => write!(f, "{name} is {text:?}, and it must be {expected}"),
            Error::NoPlace => write!(
                f,
                "the document has no root element with an end tag to insert before"
            ),
            Error::NoEndTag(name) => write!(f, "the element <{name}> has no end tag"),
            Error::ChildWithoutEndTag(parent) => {
                write!(f, "a child of the element <{parent}> has no end tag")
            }
            Error::TagsNotReadBack => write!(
                f,
                "the edited document does not read back with the tags that were written"
            ),
            Error::MoreThanTags => write!(
                f,
                "the edit would change more of the document than its tags"
            ),
        }
    }
}

impl std::error::Error for Error {}
