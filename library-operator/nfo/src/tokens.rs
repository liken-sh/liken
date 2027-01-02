//! The reader of XML. It goes through a document one token at a time, and it
//! knows where each token starts and ends in the bytes of the file.
//!
//! An `.nfo` file is often not well-formed: Jellyfin writes a bare `&` in a
//! URL, and people write files by hand. So the reader takes an unknown entity
//! as text, an attribute with no value or with no quotes, and an element whose
//! end tag is missing. It refuses everything else that breaks the rules of
//! XML 1.0. It doesn't take more on purpose, because an edit of a document
//! that was read in a wrong way would damage it.

use crate::error::Error;
use crate::names;

/// The name of an element or an attribute, and the prefix before its colon.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Name<'d> {
    pub space: &'d str,
    pub local: &'d str,
}

pub(crate) struct Start<'d> {
    pub name: Name<'d>,
    pub attributes: Vec<(Name<'d>, String)>,
}

pub(crate) enum Token<'d> {
    Start(Start<'d>),
    /// The end of an element. One that closes itself, or that has no end tag,
    /// gets this token too, with no bytes of its own.
    End,
    Text(String),
    /// A comment, a declaration, or a processing instruction.
    Other,
}

// What is open at the place of the reader. A declaration of a name space
// stands below its element. It stays when that element has no end tag, and
// the next end tag then finds it in place of an element and is refused.
enum Open<'d> {
    Element(Name<'d>),
    NameSpace,
}

pub(crate) struct Tokens<'d> {
    document: &'d [u8],
    at: usize,
    strict: bool,
    open: Vec<Open<'d>>,
    // The end tag that was read and has not closed its element yet.
    owed: Option<Name<'d>>,
}

impl<'d> Tokens<'d> {
    pub fn new(document: &'d [u8]) -> Tokens<'d> {
        Tokens {
            document,
            at: 0,
            strict: false,
            open: Vec::new(),
            owed: None,
        }
    }

    /// A reader that takes none of the common mistakes.
    pub fn strict(document: &'d [u8]) -> Tokens<'d> {
        Tokens {
            strict: true,
            ..Tokens::new(document)
        }
    }

    /// The end of the last token, which is the start of the next one.
    pub fn place(&self) -> usize {
        self.at
    }

    /// The next token, or none at the end of the document.
    pub fn next(&mut self) -> Result<Option<Token<'d>>, Error> {
        if let Some(name) = self.owed.take() {
            return self.close(name).map(Some);
        }
        let Some(byte) = self.take() else {
            return match self.open.is_empty() {
                true => Ok(None),
                false => Err(self.ended()),
            };
        };
        if byte != b'<' {
            self.at -= 1;
            return Ok(Some(Token::Text(self.text(None)?)));
        }
        match self.must()? {
            b'/' => self.end_tag(),
            b'?' => self.instruction(),
            b'!' => self.declaration(),
            _ => {
                self.at -= 1;
                self.start_tag()
            }
        }
        .map(Some)
    }

    /// Goes past the rest of the element whose start was the last token.
    pub fn skip(&mut self) -> Result<(), Error> {
        let mut depth = 1;
        while depth > 0 {
            match self.next()? {
                Some(Token::Start(_)) => depth += 1,
                Some(Token::End) => depth -= 1,
                _ => {}
            }
        }
        Ok(())
    }

    fn take(&mut self) -> Option<u8> {
        let byte = *self.document.get(self.at)?;
        self.at += 1;
        Some(byte)
    }

    fn must(&mut self) -> Result<u8, Error> {
        self.take().ok_or_else(|| self.ended())
    }

    fn ended(&self) -> Error {
        self.broken("unexpected EOF")
    }

    fn broken(&self, message: impl Into<String>) -> Error {
        let read = &self.document[..self.at];
        Error::Syntax {
            line: 1 + read.iter().filter(|byte| **byte == b'\n').count(),
            message: message.into(),
        }
    }

    fn space(&mut self) {
        while let Some(b' ' | b'\r' | b'\n' | b'\t') = self.document.get(self.at) {
            self.at += 1;
        }
    }

    fn open(&mut self, start: Start<'d>) -> Token<'d> {
        for (name, _) in &start.attributes {
            if name.space == "xmlns" || name.space.is_empty() && name.local == "xmlns" {
                self.open.push(Open::NameSpace);
            }
        }
        self.open.push(Open::Element(start.name));
        Token::Start(start)
    }

    fn close(&mut self, name: Name<'d>) -> Result<Token<'d>, Error> {
        let Some(Open::Element(open)) = self.open.pop() else {
            return Err(self.broken(format!("unexpected end element </{}>", name.local)));
        };
        if open.local != name.local {
            if self.strict {
                return Err(self.broken(format!(
                    "element <{}> closed by </{}>",
                    open.local, name.local
                )));
            }
            // The element has no end tag, so this one may close the element
            // around it.
            self.owed = Some(name);
            return Ok(Token::End);
        }
        if open.space != name.space {
            let space = match name.space {
                "" => "\"\"",
                space => space,
            };
            return Err(self.broken(format!(
                "element <{}> in space {} closed by </{}> in space {space}",
                open.local, open.space, name.local
            )));
        }
        while let Some(Open::NameSpace) = self.open.last() {
            self.open.pop();
        }
        Ok(Token::End)
    }

    fn end_tag(&mut self) -> Result<Token<'d>, Error> {
        let name = self.name("expected element name after </")?;
        self.space();
        if self.must()? != b'>' {
            return Err(self.broken(format!("invalid characters between </{} and >", name.local)));
        }
        self.close(name)
    }

    fn start_tag(&mut self) -> Result<Token<'d>, Error> {
        let name = self.name("expected element name after <")?;
        let mut attributes = Vec::new();
        loop {
            self.space();
            match self.must()? {
                b'>' => break,
                b'/' => {
                    if self.must()? != b'>' {
                        return Err(self.broken("expected /> in element"));
                    }
                    self.owed = Some(name);
                    break;
                }
                _ => self.at -= 1,
            }
            attributes.push(self.attribute()?);
        }
        Ok(self.open(Start { name, attributes }))
    }

    fn attribute(&mut self) -> Result<(Name<'d>, String), Error> {
        let name = self.name("expected attribute name in element")?;
        self.space();
        if self.must()? != b'=' {
            if self.strict {
                return Err(self.broken("attribute name without = in element"));
            }
            self.at -= 1;
            return Ok((name, name.local.to_owned()));
        }
        self.space();
        let quote = self.must()?;
        if matches!(quote, b'"' | b'\'') {
            return Ok((name, self.text(Some(quote))?));
        }
        if self.strict {
            return Err(self.broken("unquoted or missing attribute value in element"));
        }
        self.at -= 1;
        let mut value = String::new();
        loop {
            let byte = self.must()?;
            if !byte.is_ascii_alphanumeric() && !matches!(byte, b'_' | b':' | b'-') {
                self.at -= 1;
                return Ok((name, value));
            }
            value.push(char::from(byte));
        }
    }

    // A name with one colon has a prefix. `missing` is the message for a place
    // with no name.
    fn name(&mut self, missing: &str) -> Result<Name<'d>, Error> {
        let whole = self.whole_name(missing)?;
        match whole.split_once(':') {
            Some((_, local)) if local.contains(':') => Err(self.broken(missing)),
            Some((space, local)) if !space.is_empty() && !local.is_empty() => {
                Ok(Name { space, local })
            }
            _ => Ok(Name {
                space: "",
                local: whole,
            }),
        }
    }

    fn whole_name(&mut self, missing: &str) -> Result<&'d str, Error> {
        let start = self.at;
        while names::name_byte(self.must()?) {}
        self.at -= 1;
        if self.at == start {
            return Err(self.broken(missing));
        }
        let name = &self.document[start..self.at];
        std::str::from_utf8(name)
            .ok()
            .filter(|name| names::valid(name))
            .ok_or_else(|| {
                let shown = String::from_utf8_lossy(name);
                self.broken(format!("invalid XML name: {shown}"))
            })
    }

    fn instruction(&mut self) -> Result<Token<'d>, Error> {
        let target = self.whole_name("expected target name after <?")?;
        self.space();
        let start = self.at;
        let mut before = 0;
        loop {
            let byte = self.must()?;
            if before == b'?' && byte == b'>' {
                break;
            }
            before = byte;
        }
        if target == "xml" {
            let content = &self.document[start..self.at - 2];
            if let Some(version) = declared(content, b"version=").filter(|held| held != "1.0") {
                return Err(Error::Version(version));
            }
            if let Some(encoding) =
                declared(content, b"encoding=").filter(|held| !held.eq_ignore_ascii_case("utf-8"))
            {
                return Err(Error::Encoding(encoding));
            }
        }
        Ok(Token::Other)
    }

    // What follows `<!`: a comment, a CDATA section, or a declaration.
    fn declaration(&mut self) -> Result<Token<'d>, Error> {
        match self.must()? {
            b'-' => {
                if self.must()? != b'-' {
                    return Err(self.broken("invalid sequence <!- not part of <!--"));
                }
                self.comment()
            }
            b'[' => {
                for expected in b"CDATA[" {
                    if self.must()? != *expected {
                        return Err(self.broken("invalid <![ sequence"));
                    }
                }
                self.section().map(Token::Text)
            }
            _ => self.directive(),
        }
    }

    fn comment(&mut self) -> Result<Token<'d>, Error> {
        let mut before = [0; 2];
        loop {
            let byte = self.must()?;
            if before == *b"--" {
                if byte != b'>' {
                    return Err(self.broken("invalid sequence \"--\" not allowed in comments"));
                }
                return Ok(Token::Other);
            }
            before = [before[1], byte];
        }
    }

    // A declaration such as `<!DOCTYPE …>` can hold others. A bracket in quotes
    // or in a comment is not one.
    fn directive(&mut self) -> Result<Token<'d>, Error> {
        let mut quote = None;
        let mut depth = 0;
        loop {
            let mut byte = self.must()?;
            if quote.is_none() && byte == b'>' && depth == 0 {
                return Ok(Token::Other);
            }
            // A `<` that starts no comment is followed by a byte that counts
            // on its own.
            while quote.is_none() && byte == b'<' {
                match self.not_a_comment()? {
                    Some(next) => {
                        depth += 1;
                        byte = next;
                    }
                    None => byte = b' ',
                }
            }
            match quote {
                Some(open) if open == byte => quote = None,
                Some(_) => {}
                None if matches!(byte, b'\'' | b'"') => quote = Some(byte),
                None if byte == b'>' => depth -= 1,
                None => {}
            }
        }
    }

    // Goes past a comment that the `<` before it starts. Where it starts none,
    // the answer is the first byte that shows it.
    fn not_a_comment(&mut self) -> Result<Option<u8>, Error> {
        for expected in b"!--" {
            let byte = self.must()?;
            if byte != *expected {
                return Ok(Some(byte));
            }
        }
        let mut before = [0; 2];
        loop {
            let byte = self.must()?;
            if before == *b"--" && byte == b'>' {
                return Ok(None);
            }
            before = [before[1], byte];
        }
    }

    // The text of a CDATA section, where no character has a meaning.
    fn section(&mut self) -> Result<String, Error> {
        let start = self.at;
        let length = self.document[start..]
            .windows(3)
            .position(|end| end == b"]]>");
        let Some(length) = length else {
            self.at = self.document.len();
            return Err(self.broken("unexpected EOF in CDATA section"));
        };
        self.at = start + length + 3;
        let mut text = Vec::with_capacity(length);
        let mut before = 0;
        for byte in &self.document[start..start + length] {
            push_line_end(&mut text, before, *byte);
            before = *byte;
        }
        self.characters(text)
    }

    // The text up to the next `<`, or up to the quote that ends an attribute.
    fn text(&mut self, quote: Option<u8>) -> Result<String, Error> {
        let mut text = Vec::new();
        let mut before = [0; 2];
        while let Some(byte) = self.take() {
            if quote.is_none() && before == *b"]]" && byte == b'>' {
                return Err(self.broken("unescaped ]]> not in CDATA section"));
            }
            if byte == b'<' {
                if quote.is_some() {
                    return Err(self.broken("unescaped < inside quoted string"));
                }
                self.at -= 1;
                break;
            }
            if quote == Some(byte) {
                break;
            }
            if byte == b'&' {
                self.entity(&mut text)?;
                before = [0; 2];
                continue;
            }
            push_line_end(&mut text, before[1], byte);
            before = [before[1], byte];
        }
        self.characters(text)
    }

    // The character that an entity stands for, or the entity as it is where it
    // stands for none.
    fn entity(&mut self, text: &mut Vec<u8>) -> Result<(), Error> {
        let start = self.at - 1;
        let found = if self.must()? == b'#' {
            self.numbered()?
        } else {
            self.at -= 1;
            self.named()?
        };
        if let Some(character) = found {
            text.extend(character.encode_utf8(&mut [0; 4]).as_bytes());
            return Ok(());
        }
        let entity = &self.document[start..self.at];
        if self.strict {
            let end = if entity.ends_with(b";") {
                ""
            } else {
                " (no semicolon)"
            };
            let shown = String::from_utf8_lossy(entity);
            return Err(self.broken(format!("invalid character entity {shown}{end}")));
        }
        text.extend(entity);
        Ok(())
    }

    fn numbered(&mut self) -> Result<Option<char>, Error> {
        let mut byte = self.must()?;
        let radix = if byte == b'x' { 16 } else { 10 };
        if radix == 16 {
            byte = self.must()?;
        }
        let start = self.at - 1;
        while char::from(byte).is_digit(radix) {
            byte = self.must()?;
        }
        if byte != b';' {
            self.at -= 1;
            return Ok(None);
        }
        let code = self.document[start..self.at - 1]
            .iter()
            .try_fold(None, |code: Option<u32>, digit| {
                let digit = char::from(*digit).to_digit(radix)?;
                let code = code.unwrap_or(0) * radix + digit;
                (code <= u32::from(char::MAX)).then_some(Some(code))
            })
            .flatten();
        // A surrogate is no character, and it reads as the sign for that.
        Ok(code.map(|code| char::from_u32(code).unwrap_or(char::REPLACEMENT_CHARACTER)))
    }

    fn named(&mut self) -> Result<Option<char>, Error> {
        let start = self.at;
        let mut byte = self.must()?;
        while names::name_byte(byte) {
            byte = self.must()?;
        }
        if byte != b';' {
            self.at -= 1;
            return Ok(None);
        }
        Ok(match &self.document[start..self.at - 1] {
            b"lt" => Some('<'),
            b"gt" => Some('>'),
            b"amp" => Some('&'),
            b"apos" => Some('\''),
            b"quot" => Some('"'),
            _ => None,
        })
    }

    // Text has to be UTF-8, with no control character but the white space.
    fn characters(&self, text: Vec<u8>) -> Result<String, Error> {
        let (text, whole) = match String::from_utf8(text) {
            Ok(text) => (text, true),
            Err(error) => {
                let valid = error.utf8_error().valid_up_to();
                let text = String::from_utf8_lossy(&error.as_bytes()[..valid]);
                (text.into_owned(), false)
            }
        };
        if let Some(character) = text.chars().find(|character| !allowed(*character)) {
            let code = u32::from(character);
            return Err(self.broken(format!("illegal character code U+{code:04X}")));
        }
        if !whole {
            return Err(self.broken("invalid UTF-8"));
        }
        Ok(text)
    }
}

/// Whether a document can hold this character.
pub(crate) fn allowed(character: char) -> bool {
    !matches!(character, '\0'..='\u{8}' | '\u{B}' | '\u{C}' | '\u{E}'..='\u{1F}' | '\u{FFFE}' | '\u{FFFF}')
}

// Every end of a line reads as one `\n`.
fn push_line_end(text: &mut Vec<u8>, before: u8, byte: u8) {
    match byte {
        b'\r' => text.push(b'\n'),
        b'\n' if before == b'\r' => {}
        _ => text.push(byte),
    }
}

// The value of one parameter of an XML declaration, such as `version="1.0"`.
// An empty value counts as none.
fn declared(content: &[u8], parameter: &[u8]) -> Option<String> {
    let mut rest = content;
    loop {
        let at = rest
            .windows(parameter.len())
            .position(|window| window == parameter)?;
        let quote = *rest.get(at + parameter.len())?;
        rest = &rest[at + parameter.len() + 1..];
        if matches!(quote, b'\'' | b'"') {
            let end = rest.iter().position(|byte| *byte == quote)?;
            return Some(String::from_utf8_lossy(&rest[..end]).into_owned())
                .filter(|value| !value.is_empty());
        }
    }
}
