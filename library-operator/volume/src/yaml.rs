//! The YAML of the files on a volume. Two programs in Go wrote these files with
//! the library yaml.v3 for a long time, and people edit them, so this reads what
//! that library reads, and writes the same bytes.

pub(crate) mod float;
mod scalar;
mod tree;
mod write;

pub(crate) use scalar::Plain;
pub(crate) use tree::{Content, Node, parse, parse_with_aliases};
pub(crate) use write::{Value, text_of};

use std::collections::BTreeMap;

use crate::time::Time;

/// What is wrong with a text, and where.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Fault {
    pub line: usize,
    pub message: String,
}

impl Fault {
    pub(crate) fn at(node: &Node, message: impl Into<String>) -> Self {
        Self {
            line: node.line,
            message: message.into(),
        }
    }

    fn wanted(node: &Node, wanted: &str) -> Self {
        Self::at(node, format!("{} is not {wanted}", node.describe()))
    }
}

/// The names of the fields that a file has and its type doesn't.
pub(crate) type Unknown = Vec<String>;

/// A type that a field of a file can have.
pub(crate) trait Field: Default {
    /// Reads a node that is not null.
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault>;

    /// A null is the same as no value.
    fn read_or_null(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        if node.is_null()? {
            return Ok(Self::default());
        }
        Self::read(node, unknown)
    }

    fn value(&self) -> Value;

    /// Whether a field that is left out when it has nothing is left out.
    fn absent(&self) -> bool;
}

impl Field for String {
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        node.text()
    }

    fn value(&self) -> Value {
        Value::Text(self.clone())
    }

    fn absent(&self) -> bool {
        self.is_empty()
    }
}

impl Field for bool {
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        match node.plain()? {
            Plain::Bool(value) => Ok(value),
            // People write these for yes and no. YAML 1.1 had them, and the
            // newer one reads a text.
            Plain::Text => match node.text()?.as_str() {
                "y" | "Y" | "yes" | "Yes" | "YES" | "on" | "On" | "ON" => Ok(true),
                "n" | "N" | "no" | "No" | "NO" | "off" | "Off" | "OFF" => Ok(false),
                _ => Err(Fault::wanted(node, "true or false")),
            },
            _ => Err(Fault::wanted(node, "true or false")),
        }
    }

    fn value(&self) -> Value {
        Value::Plain(self.to_string())
    }

    fn absent(&self) -> bool {
        !self
    }
}

impl Field for i64 {
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        match node.plain()? {
            Plain::Int(value) => Ok(value),
            #[expect(
                clippy::cast_possible_truncation,
                reason = "the part after the point is dropped, and the limit is checked"
            )]
            Plain::Float(value) if value.abs() < 9.3e18 => Ok(value as i64),
            _ => Err(Fault::wanted(node, "a whole number")),
        }
    }

    fn value(&self) -> Value {
        Value::Plain(self.to_string())
    }

    fn absent(&self) -> bool {
        *self == 0
    }
}

impl Field for f64 {
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        match node.plain()? {
            #[expect(clippy::cast_precision_loss, reason = "the field has this precision")]
            Plain::Int(value) => Ok(value as f64),
            #[expect(clippy::cast_precision_loss, reason = "the field has this precision")]
            Plain::Large(value) => Ok(value as f64),
            Plain::Float(value) => Ok(value),
            _ => Err(Fault::wanted(node, "a number")),
        }
    }

    fn value(&self) -> Value {
        Value::Plain(float::written(&format!("{self:e}")))
    }

    fn absent(&self) -> bool {
        *self == 0.0
    }
}

impl Field for f32 {
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        #[expect(
            clippy::cast_possible_truncation,
            reason = "the field has this precision"
        )]
        f64::read(node, unknown).map(|value| value as f32)
    }

    fn value(&self) -> Value {
        Value::Plain(float::written(&format!("{self:e}")))
    }

    fn absent(&self) -> bool {
        *self == 0.0
    }
}

impl Field for Time {
    fn read(node: &Node, _: &mut Unknown) -> Result<Self, Fault> {
        match node.plain()? {
            Plain::Time(time) => Ok(time),
            _ => Time::parse(&node.text()?).ok_or_else(|| Fault::wanted(node, "a time")),
        }
    }

    fn value(&self) -> Value {
        Value::Plain(self.to_string())
    }

    fn absent(&self) -> bool {
        self.is_zero()
    }
}

impl<T: Field> Field for Option<T> {
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        T::read(node, unknown).map(Some)
    }

    fn value(&self) -> Value {
        self.as_ref()
            .map_or_else(|| Value::Plain("null".into()), Field::value)
    }

    fn absent(&self) -> bool {
        self.is_none()
    }
}

impl<T: Field> Field for Vec<T> {
    // A null in a list is no entry.
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        let Content::List(nodes) = &node.content else {
            return Err(Fault::wanted(node, "a list"));
        };
        let mut list = Self::with_capacity(nodes.len());
        for node in nodes {
            if !node.is_null()? {
                list.push(T::read(node, unknown)?);
            }
        }
        Ok(list)
    }

    fn value(&self) -> Value {
        Value::List(self.iter().map(Field::value).collect())
    }

    fn absent(&self) -> bool {
        self.is_empty()
    }
}

impl<T: Field> Field for BTreeMap<String, T> {
    fn read(node: &Node, unknown: &mut Unknown) -> Result<Self, Fault> {
        let mut map = Self::new();
        for (name, node) in node.fields()? {
            map.insert(name, T::read_or_null(node, unknown)?);
        }
        Ok(map)
    }

    fn value(&self) -> Value {
        let mut names: Vec<&String> = self.keys().collect();
        names.sort_by(|a, b| write::name_order(a, b));
        let fields = names
            .into_iter()
            .map(|name| (name.clone(), self[name].value()));
        Value::Map(fields.collect())
    }

    fn absent(&self) -> bool {
        self.is_empty()
    }
}

/// Makes a record of a file: a struct with public fields, and how each is
/// written. A field after `always` is written also when it has nothing. The
/// others are left out then.
macro_rules! record {
    (
        $(#[$about:meta])*
        $name:ident $($flow:ident)? {
            $( $(#[$field_about:meta])* $field:ident: $type:ty = $($always:ident)? $yaml:literal, )*
        }
    ) => {
        $(#[$about])*
        #[derive(Clone, Debug, Default, PartialEq)]
        pub struct $name {
            $( $(#[$field_about])* pub $field: $type, )*
        }

        impl $crate::yaml::Field for $name {
            fn read(
                node: &$crate::yaml::Node,
                unknown: &mut $crate::yaml::Unknown,
            ) -> Result<Self, $crate::yaml::Fault> {
                let mut record = Self::default();
                for (name, node) in node.fields()? {
                    match name.as_str() {
                        $( $yaml => record.$field = $crate::yaml::Field::read_or_null(node, unknown)?, )*
                        _ => unknown.push(name),
                    }
                }
                Ok(record)
            }

            fn value(&self) -> $crate::yaml::Value {
                let mut fields = Vec::new();
                $(
                    if record!(@is_always $($always)?) || !$crate::yaml::Field::absent(&self.$field) {
                        let value = $crate::yaml::Field::value(&self.$field);
                        fields.push(($yaml.to_owned(), value));
                    }
                )*
                record!(@map $($flow)?)(fields)
            }

            fn absent(&self) -> bool {
                $( $crate::yaml::Field::absent(&self.$field) && )* true
            }
        }
    };
    (@is_always always) => { true };
    (@is_always) => { false };
    (@map flow) => { $crate::yaml::Value::Flow };
    (@map) => { $crate::yaml::Value::Map };
}
pub(crate) use record;
