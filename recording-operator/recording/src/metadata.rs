use std::collections::BTreeMap;

use jiff::Timestamp;
use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};

use crate::Unknown;
use crate::json::is_zero;

/// A kind of the Kubernetes API, and an object of it.
pub trait Object: Clone + Serialize + DeserializeOwned + Send + Sync + 'static {
    const GROUP: &'static str;
    const VERSION: &'static str = "v1alpha1";
    const KIND: &'static str;
    /// The name of the kind in a path, such as `recorders`.
    const PLURAL: &'static str;
    const NAMESPACED: bool = true;

    fn metadata(&self) -> &Metadata;

    fn api_version() -> String {
        format!("{}/{}", Self::GROUP, Self::VERSION)
    }

    /// The path of all objects in a namespace. A kind of the whole cluster has no
    /// namespace, and an empty one means every namespace.
    fn collection(namespace: &str) -> String {
        let (group, version, plural) = (Self::GROUP, Self::VERSION, Self::PLURAL);
        if Self::NAMESPACED && !namespace.is_empty() {
            return format!("/apis/{group}/{version}/namespaces/{namespace}/{plural}");
        }
        format!("/apis/{group}/{version}/{plural}")
    }

    /// The path of one object.
    fn path(namespace: &str, name: &str) -> String {
        format!("{}/{name}", Self::collection(namespace))
    }
}

/// What these programs read of an object's metadata.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Metadata {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub namespace: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub uid: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub resource_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub generation: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub annotations: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub finalizers: Vec<String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub creation_timestamp: Option<Timestamp>,
    #[serde(skip_serializing_if = "is_zero")]
    pub deletion_timestamp: Option<Timestamp>,
    #[serde(flatten)]
    pub other: Unknown,
}
