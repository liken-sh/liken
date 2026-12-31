use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::Unknown;
use crate::json::is_zero;

/// `True`, `False`, or `Unknown`. It's empty in a condition that nobody wrote.
pub type ConditionStatus = String;

/// What an operator says about an object.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Condition {
    #[serde(rename = "type")]
    pub kind: String,
    pub status: ConditionStatus,
    /// The generation of the object that the operator saw.
    #[serde(skip_serializing_if = "is_zero")]
    pub observed_generation: i64,
    pub reason: String,
    pub message: String,
    pub last_transition_time: Timestamp,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Condition {
    pub fn is_true(&self) -> bool {
        self.status == "True"
    }
}

/// The conditions of an object.
pub trait Conditions {
    /// Returns the condition with this type.
    fn named(&self, kind: &str) -> Option<&Condition>;
}

impl Conditions for [Condition] {
    fn named(&self, kind: &str) -> Option<&Condition> {
        self.iter().find(|each| each.kind == kind)
    }
}
