//! Makes objects from the schema of a CRD.

use std::fs;

use serde_json::{Map, Value, json};

/// The schema of the only version of a CRD, by its path below the repository.
pub fn schema_of(path: &str) -> Value {
    let path = format!("{}/../../{path}", env!("CARGO_MANIFEST_DIR"));
    let text = fs::read_to_string(&path).unwrap_or_else(|err| panic!("reading {path}: {err}"));
    let crd: Value = serde_yaml_ng::from_str(&text).unwrap();
    crd["spec"]["versions"][0]["schema"]["openAPIV3Schema"].clone()
}

/// Makes an object that has every field of the schema. No two values are the same where the
/// type leaves a choice, so two fields that change places show.
#[derive(Default)]
pub struct Maker {
    pub values: u32,
    /// What every object has beside the fields of its schema.
    pub extra: Option<(String, Value)>,
}

impl Maker {
    pub fn object(&mut self, kind: &str, api_version: &str, schema: &Value) -> Value {
        let mut object = self.value(schema);
        object["apiVersion"] = json!(api_version);
        object["kind"] = json!(kind);
        object["metadata"] = json!({
            "name": "an-object",
            "namespace": "music",
            "uid": "b7e0c1c2-0d8a-4a55-9a3e-4d6c0a9f7b11",
            "resourceVersion": "4711",
            "generation": 7,
            "annotations": {"example.org/note": "kept"},
            "finalizers": ["example.org/finalizer"],
            "creationTimestamp": "2026-12-31T09:00:00Z",
            "deletionTimestamp": "2026-12-31T09:30:00Z",
        });
        object
    }

    fn value(&mut self, schema: &Value) -> Value {
        self.values += 1;
        let number = self.values;
        if let Some(choices) = schema["enum"].as_array() {
            return choices[number as usize % choices.len()].clone();
        }
        match schema["type"].as_str() {
            Some("object") => self.fields(schema),
            Some("array") => json!([self.value(&schema["items"]), self.value(&schema["items"])]),
            Some("boolean") => json!(true),
            Some("integer") => json!(number),
            Some("number") => json!(f64::from(number) + 0.25),
            Some("string") if schema["format"] == "date-time" => {
                json!(format!(
                    "2026-12-31T10:{:02}:{:02}.5Z",
                    number / 60 % 60,
                    number % 60
                ))
            }
            Some("string") => json!(format!("text {number}")),
            other => panic!("a schema with the type {other:?}: {schema}"),
        }
    }

    fn fields(&mut self, schema: &Value) -> Value {
        let mut fields = Map::new();
        for (name, each) in schema["properties"].as_object().into_iter().flatten() {
            fields.insert(name.clone(), self.value(each));
        }
        if schema["additionalProperties"].is_object() {
            fields.insert("1".into(), self.value(&schema["additionalProperties"]));
            fields.insert("2".into(), self.value(&schema["additionalProperties"]));
        } else if let Some((name, value)) = &self.extra {
            fields.insert(name.clone(), value.clone());
        }
        Value::Object(fields)
    }
}
