//! The objects of the fake API server, and the changes that its watches send.

use recording::Object;
use serde_json::{Map, Value, json};
use std::collections::{BTreeMap, BTreeSet};

#[derive(Default)]
pub(super) struct Store {
    version: u64,
    kinds: BTreeMap<String, Kind>,
    pub(super) news: Vec<News>,
    /// The oldest version from which a watch can start.
    oldest: u64,
    /// The namespaces that are being deleted.
    pub(super) terminating: BTreeSet<String>,
}

struct Kind {
    api_version: String,
    kind: &'static str,
    /// By namespace and name.
    objects: BTreeMap<(String, String), Value>,
    pruned: Vec<Vec<String>>,
}

/// Something that the open watches send.
#[derive(Clone)]
pub(super) enum News {
    Change {
        version: u64,
        plural: String,
        what: &'static str,
        object: Value,
    },
    Bookmark {
        version: u64,
    },
    /// Only for the watches that are open now.
    Line(String),
}

/// Why the API server refuses a write.
pub(super) enum Refusal {
    NotFound,
    Conflict(String),
    Exists,
    Terminating,
    Invalid(String),
    /// The new object names a version.
    HasVersion,
}

fn metadata(object: &mut Value) -> &mut Map<String, Value> {
    if !object["metadata"].is_object() {
        object["metadata"] = json!({});
    }
    object["metadata"].as_object_mut().expect("it is an object")
}

fn text(object: &Value, field: &str) -> String {
    object["metadata"][field]
        .as_str()
        .unwrap_or_default()
        .to_string()
}

fn key(object: &Value) -> (String, String) {
    (text(object, "namespace"), text(object, "name"))
}

impl Store {
    pub(super) fn define<T: Object>(&mut self) {
        self.kinds.entry(T::PLURAL.to_string()).or_insert(Kind {
            api_version: T::api_version(),
            kind: T::KIND,
            objects: BTreeMap::new(),
            pruned: Vec::new(),
        });
    }

    pub(super) fn undefine(&mut self, plural: &str) {
        let keys: Vec<_> = self.kind(plural).objects.keys().cloned().collect();
        for key in keys {
            self.remove(plural, &key);
        }
        self.kinds.remove(plural);
    }

    pub(super) fn defines(&self, plural: &str) -> bool {
        self.kinds.contains_key(plural)
    }

    pub(super) fn prune(&mut self, plural: &str, field: &str) {
        let field = field.split('.').map(str::to_string).collect();
        self.kind(plural).pruned.push(field);
    }

    fn kind(&mut self, plural: &str) -> &mut Kind {
        self.kinds
            .get_mut(plural)
            .unwrap_or_else(|| panic!("the test defined no {plural}"))
    }

    pub(super) fn version(&self) -> u64 {
        self.version
    }

    pub(super) fn is_forgotten(&self, version: u64) -> bool {
        version < self.oldest
    }

    pub(super) fn compact(&mut self) {
        self.version += 1;
        self.oldest = self.version;
    }

    pub(super) fn say(&mut self, line: &str) {
        self.news.push(News::Line(line.to_string()));
    }

    pub(super) fn bookmark(&mut self) {
        let version = self.version;
        self.news.push(News::Bookmark { version });
    }

    pub(super) fn get(&self, plural: &str, namespace: &str, name: &str) -> Option<Value> {
        let key = (namespace.to_string(), name.to_string());
        self.kinds.get(plural)?.objects.get(&key).cloned()
    }

    /// The objects of a namespace, or all when it is empty.
    pub(super) fn list(&self, plural: &str, namespace: &str) -> Vec<Value> {
        let Some(kind) = self.kinds.get(plural) else {
            return Vec::new();
        };
        kind.objects
            .iter()
            .filter(|((of, _), _)| namespace.is_empty() || of == namespace)
            .map(|(_, object)| object.clone())
            .collect()
    }

    /// Stores the object at the next version.
    fn store(&mut self, plural: &str, mut object: Value, what: &'static str) -> Value {
        self.version += 1;
        let version = self.version;
        let kind = self.kind(plural);
        object["apiVersion"] = kind.api_version.clone().into();
        object["kind"] = kind.kind.into();
        metadata(&mut object).insert("resourceVersion".into(), version.to_string().into());
        if what == "DELETED" {
            kind.objects.remove(&key(&object));
        } else {
            for field in &kind.pruned {
                remove_field(&mut object, field);
            }
            kind.objects.insert(key(&object), object.clone());
        }
        self.news.push(News::Change {
            version,
            plural: plural.to_string(),
            what,
            object: object.clone(),
        });
        object
    }

    pub(super) fn follow(&mut self, plural: &str, what: &'static str, object: Value) {
        let version = object["metadata"]["resourceVersion"].as_str();
        let version = version.and_then(|version| version.parse().ok());
        self.version = version.map_or(self.version, |version: u64| version - 1);
        self.store(plural, object, what);
    }

    pub(super) fn put(&mut self, plural: &str, mut object: Value, now: &jiff::Timestamp) -> Value {
        let (namespace, name) = key(&object);
        let Some(held) = self.get(plural, &namespace, &name) else {
            return self.add(plural, object, now);
        };
        object["metadata"] = held["metadata"].clone();
        self.replace(plural, object)
    }

    fn add(&mut self, plural: &str, mut object: Value, now: &jiff::Timestamp) -> Value {
        let version = self.version;
        let name = text(&object, "name");
        let metadata = metadata(&mut object);
        metadata
            .entry("uid")
            .or_insert_with(|| format!("uid-{name}-{version}").into());
        metadata.insert("generation".into(), 1.into());
        metadata
            .entry("creationTimestamp")
            .or_insert_with(|| now.strftime("%Y-%m-%dT%H:%M:%SZ").to_string().into());
        self.store(plural, object, "ADDED")
    }

    /// Replaces an object. One that didn't change keeps its version, and no watch hears of
    /// it.
    pub(super) fn replace(&mut self, plural: &str, mut object: Value) -> Value {
        let (namespace, name) = key(&object);
        let held = self
            .get(plural, &namespace, &name)
            .expect("the caller has read it");
        if held == object {
            return held;
        }
        if held["spec"] != object["spec"] {
            let generation = held["metadata"]["generation"].as_i64().unwrap_or_default();
            metadata(&mut object).insert("generation".into(), (generation + 1).into());
        }
        if !object["metadata"]["deletionTimestamp"].is_null() && !holds_finalizer(&object) {
            return self.store(plural, object, "DELETED");
        }
        self.store(plural, object, "MODIFIED")
    }

    fn remove(&mut self, plural: &str, key: &(String, String)) {
        if let Some(object) = self.get(plural, &key.0, &key.1) {
            self.store(plural, object, "DELETED");
        }
    }

    pub(super) fn delete(
        &mut self,
        plural: &str,
        namespace: &str,
        name: &str,
        now: &jiff::Timestamp,
    ) {
        let Some(mut object) = self.get(plural, namespace, name) else {
            return;
        };
        if !holds_finalizer(&object) {
            self.store(plural, object, "DELETED");
            return;
        }
        let now = now.strftime("%Y-%m-%dT%H:%M:%SZ").to_string();
        metadata(&mut object).insert("deletionTimestamp".into(), now.into());
        self.replace(plural, object);
    }

    /// What a POST does.
    pub(super) fn create(
        &mut self,
        plural: &str,
        namespace: &str,
        mut object: Value,
        now: &jiff::Timestamp,
    ) -> Result<Value, Refusal> {
        if !namespace.is_empty() {
            metadata(&mut object).insert("namespace".into(), namespace.into());
        }
        let name = text(&object, "name");
        if name.is_empty() {
            return Err(Refusal::Invalid("name or generateName is required".into()));
        }
        if self.terminating.contains(namespace) {
            return Err(Refusal::Terminating);
        }
        if !text(&object, "resourceVersion").is_empty() {
            return Err(Refusal::HasVersion);
        }
        if self.get(plural, namespace, &name).is_some() {
            return Err(Refusal::Exists);
        }
        for field in ["uid", "creationTimestamp", "deletionTimestamp"] {
            // Only the API server says these.
            metadata(&mut object).remove(field);
        }
        if let Some(fields) = object.as_object_mut() {
            // It is a subresource.
            fields.remove("status");
        }
        Ok(self.add(plural, object, now))
    }

    /// What a merge patch does. One of the object leaves the status alone, and one of the
    /// status changes nothing else.
    pub(super) fn patch(
        &mut self,
        plural: &str,
        (namespace, name): (&str, &str),
        patch: &Value,
        is_status: bool,
    ) -> Result<Value, Refusal> {
        let held = self.get(plural, namespace, name).ok_or(Refusal::NotFound)?;
        let expected = |field: &str| patch["metadata"][field].as_str().map(str::to_string);
        if expected("resourceVersion")
            .is_some_and(|version| version != text(&held, "resourceVersion"))
        {
            return Err(Refusal::Conflict(
                "the object has been modified; please apply your changes to the latest version and try again"
                    .to_string(),
            ));
        }
        if let Some(uid) = expected("uid").filter(|uid| *uid != text(&held, "uid")) {
            let precondition = format!(
                "Precondition failed: UID in precondition: {uid}, UID in object meta: {}",
                text(&held, "uid")
            );
            return Err(Refusal::Conflict(precondition));
        }
        let mut merged = held.clone();
        merge(&mut merged, patch);
        let mut next = held.clone();
        if is_status {
            set(&mut next, "status", &merged);
        } else {
            set(&mut next, "spec", &merged);
            for field in ["annotations", "labels", "finalizers"] {
                let value = merged["metadata"][field].clone();
                if value.is_null() {
                    metadata(&mut next).remove(field);
                } else {
                    metadata(&mut next).insert(field.into(), value);
                }
            }
        }
        for field in &self.kind(plural).pruned {
            remove_field(&mut next, field);
        }
        Ok(self.replace(plural, next))
    }
}

fn set(object: &mut Value, field: &str, from: &Value) {
    match from.get(field) {
        Some(value) => object[field] = value.clone(),
        None => {
            object
                .as_object_mut()
                .and_then(|fields| fields.remove(field));
        }
    }
}

fn holds_finalizer(object: &Value) -> bool {
    object["metadata"]["finalizers"]
        .as_array()
        .is_some_and(|finalizers| !finalizers.is_empty())
}

fn remove_field(object: &mut Value, field: &[String]) {
    match field {
        [] => {}
        [last] => {
            object
                .as_object_mut()
                .and_then(|fields| fields.remove(last));
        }
        [first, rest @ ..] => {
            if let Some(next) = object.get_mut(first) {
                remove_field(next, rest);
            }
        }
    }
}

/// A JSON merge patch (RFC 7386).
fn merge(target: &mut Value, patch: &Value) {
    let Value::Object(patch) = patch else {
        *target = patch.clone();
        return;
    };
    if !target.is_object() {
        *target = json!({});
    }
    let target = target.as_object_mut().expect("it is an object");
    for (field, value) in patch {
        if value.is_null() {
            target.remove(field);
        } else {
            merge(target.entry(field.clone()).or_insert(Value::Null), value);
        }
    }
}
