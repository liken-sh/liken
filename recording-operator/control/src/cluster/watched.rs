//! An object of a watch. One that a program can't read must not end the watch, because
//! the other objects of the kind go on changing. So the watch keeps each object either
//! way, and [`Watched::object`] says which it is.

use crate::decoding;
use k8s_openapi::apimachinery::pkg::apis::meta::v1::ObjectMeta;
use kube::core::ApiResource;
use recording::Object;
use serde::{Deserialize, Deserializer};
use serde_json::Value;
use std::borrow::Cow;
use std::sync::Arc;

pub(super) struct Watched<T> {
    meta: ObjectMeta,
    pub(super) object: Result<Arc<T>, String>,
}

// kube's watcher wants this, and the types of the objects don't all have it.
impl<T> std::fmt::Debug for Watched<T> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Watched")
            .field("name", &self.meta.name)
            .field("unreadable", &self.object.as_ref().err())
            .finish_non_exhaustive()
    }
}

impl<T> Clone for Watched<T> {
    fn clone(&self) -> Self {
        Self {
            meta: self.meta.clone(),
            object: self.object.clone(),
        }
    }
}

impl<'de, T: Object> Deserialize<'de> for Watched<T> {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let mut value = Value::deserialize(deserializer)?;
        if let Some(metadata) = value.get_mut("metadata").and_then(Value::as_object_mut) {
            // No program reads it, and it is often longer than the rest of the object.
            metadata.remove("managedFields");
        }
        // A null means the same as a field that isn't there.
        decoding::without_nulls(&mut value);
        let metadata = value.get("metadata").cloned().unwrap_or_default();
        let meta = decoding::from_value(metadata).map_err(serde::de::Error::custom)?;
        let object = decoding::from_value(value).map(Arc::new);
        Ok(Self { meta, object })
    }
}

impl<T: Object> kube::Resource for Watched<T> {
    type DynamicType = ApiResource;
    type Scope = kube::core::DynamicResourceScope;

    fn kind(of: &ApiResource) -> Cow<'_, str> {
        of.kind.as_str().into()
    }
    fn group(of: &ApiResource) -> Cow<'_, str> {
        of.group.as_str().into()
    }
    fn version(of: &ApiResource) -> Cow<'_, str> {
        of.version.as_str().into()
    }
    fn plural(of: &ApiResource) -> Cow<'_, str> {
        of.plural.as_str().into()
    }
    fn meta(&self) -> &ObjectMeta {
        &self.meta
    }
    fn meta_mut(&mut self) -> &mut ObjectMeta {
        &mut self.meta
    }
}

pub(super) fn resource_of<T: Object>() -> ApiResource {
    ApiResource {
        group: T::GROUP.to_string(),
        version: T::VERSION.to_string(),
        api_version: T::api_version(),
        kind: T::KIND.to_string(),
        plural: T::PLURAL.to_string(),
    }
}
