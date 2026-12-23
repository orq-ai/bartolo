use super::runtime::Error;
use serde::{Deserialize, Deserializer, Serialize};
use serde_json::Value;
use std::sync::OnceLock;

/// A field whose value is allowed to be null, but must be present.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum Nullable<T> {
    Null,
    Value(T),
}

/// A nullable patch field. Missing is omitted, Null sends an explicit null.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum Presence<T> {
    #[default]
    #[serde(skip)]
    Missing,
    Null,
    Value(T),
}

impl<T> Presence<T> {
    pub fn is_missing(&self) -> bool {
        matches!(self, Self::Missing)
    }
}

#[allow(dead_code)] // Only schemas with required nullable fields use this.
pub(super) fn required_nullable<'de, D, T>(decoder: D) -> Result<Nullable<T>, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    Nullable::deserialize(decoder)
}

pub(super) fn schema() -> &'static Value {
    static DATA: OnceLock<Value> = OnceLock::new();
    DATA.get_or_init(|| {
        serde_json::from_str(include_str!("schema.json")).expect("generated schema")
    })
}

pub(super) fn types() -> &'static Value {
    &schema()["types"]
}

pub(super) fn array(value: &Value) -> &[Value] {
    value.as_array().map(Vec::as_slice).unwrap_or_default()
}

pub(super) fn validate(value: &mut Value, rule: &Value, input: bool) -> Result<(), Error> {
    check(value, rule, input, 0)
}

fn invalid(message: &str) -> Error {
    Error::Validation(message.into())
}

fn check(value: &mut Value, rule: &Value, input: bool, depth: usize) -> Result<(), Error> {
    if depth > 128 {
        return Err(invalid("model nesting exceeds 128 levels"));
    }
    let kind = rule["kind"].as_str().unwrap_or("any");
    if kind == "any" || (value.is_null() && rule["nullable"] == true) {
        return Ok(());
    }
    let shape = &types()[kind];
    if let Some(fields) = shape["fields"].as_array() {
        let map = value
            .as_object_mut()
            .ok_or_else(|| invalid("expected object"))?;
        for field in fields {
            let name = field["wire"].as_str().unwrap();
            if field[if input { "readOnly" } else { "writeOnly" }] == true {
                map.remove(name);
            } else if let Some(child) = map.get_mut(name) {
                check(child, &field["type"], input, depth + 1)?;
            } else if field["required"] == true {
                return Err(invalid(&format!("missing field {name}")));
            }
        }
        if shape["closed"] == true || !shape["extra"].is_null() {
            for (name, child) in map {
                if !fields.iter().any(|f| f["wire"] == *name) {
                    if shape["closed"] == true {
                        return Err(invalid("unexpected object property"));
                    }
                    check(child, &shape["extra"], input, depth + 1)?;
                }
            }
        }
        return Ok(());
    }
    if let Some(values) = shape["enum"].as_array() {
        if values.contains(value) {
            return Ok(());
        }
        // Accept future values of the same wire type only on reads.
        if !input {
            let base = serde_json::json!({"kind": shape["base"]});
            return check(value, &base, false, depth + 1);
        }
        return Err(invalid("unsupported enum value"));
    }
    if !shape["collection"].is_null() {
        return check(value, &shape["collection"], input, depth + 1);
    }
    if let Some(variants) = shape["variants"].as_array() {
        if value.is_null() {
            return Err(invalid("unexpected null"));
        }
        if let Some(selected) = tag(shape, value) {
            return check(value, selected, input, depth + 1);
        }
        if input {
            if shape["tagged"] == true {
                return Err(invalid("missing or unknown discriminator"));
            }
            let mut selected = None;
            for candidate in variants {
                let mut copy = value.clone();
                if check(&mut copy, candidate, true, depth + 1).is_ok() {
                    if selected.is_some() {
                        return Err(invalid("ambiguous oneOf"));
                    }
                    selected = Some(copy);
                    if shape["oneOf"] != true {
                        break;
                    }
                }
            }
            if let Some(selected) = selected {
                *value = selected;
                return Ok(());
            }
            return Err(invalid("no matching union variant"));
        }
        // Unknown response alternatives are retained by the generated enum.
        return Ok(());
    }
    match kind {
        "string" => {
            let s = value.as_str().ok_or_else(|| invalid("expected string"))?;
            length(s.chars().count(), rule)?;
            if let Some(pattern) = rule["pattern"].as_str() {
                let re = regex::Regex::new(pattern).map_err(|_| invalid("invalid pattern"))?;
                if !re.is_match(s) {
                    return Err(invalid("pattern mismatch"));
                }
            }
        }
        "integer" | "number" => {
            if kind == "integer" && !value.is_i64() && !value.is_u64() {
                return Err(invalid("expected integer"));
            }
            let n = value.as_f64().ok_or_else(|| invalid("expected number"))?;
            if let Some(min) = rule["min"].as_f64() {
                if n < min || (rule["exclusiveMin"] == true && n == min) {
                    return Err(invalid("below minimum"));
                }
            }
            if let Some(max) = rule["max"].as_f64() {
                if n > max || (rule["exclusiveMax"] == true && n == max) {
                    return Err(invalid("above maximum"));
                }
            }
            if let Some(step) = rule["multipleOf"].as_f64().filter(|v| *v > 0.0) {
                let ratio = n / step;
                if !ratio.is_finite()
                    || (ratio - ratio.round()).abs() > f64::EPSILON * ratio.abs().max(1.0)
                {
                    return Err(invalid("multipleOf mismatch"));
                }
            }
        }
        "boolean" if value.is_boolean() => {}
        "binary" if value.is_array() => {}
        "array" => {
            let items = value
                .as_array_mut()
                .ok_or_else(|| invalid("expected array"))?;
            length(items.len(), rule)?;
            for item in items {
                check(item, &rule["item"], input, depth + 1)?;
            }
        }
        "map" => {
            let items = value
                .as_object_mut()
                .ok_or_else(|| invalid("expected map"))?;
            for item in items.values_mut() {
                check(item, &rule["item"], input, depth + 1)?;
            }
        }
        _ => return Err(invalid(&format!("expected {kind}"))),
    }
    Ok(())
}

fn length(size: usize, rule: &Value) -> Result<(), Error> {
    let n = size as u64;
    if rule["minLength"].as_u64().is_some_and(|min| n < min)
        || rule["maxLength"].as_u64().is_some_and(|max| n > max)
    {
        return Err(invalid("length outside allowed range"));
    }
    Ok(())
}

fn tag<'a>(shape: &'a Value, value: &Value) -> Option<&'a Value> {
    let property = shape["property"].as_str()?;
    match value.get(property)? {
        Value::String(tag) => shape["tags"].get(tag).or_else(|| {
            array(&shape["tagPatterns"]).iter().find_map(|entry| {
                let re = regex::Regex::new(entry["pattern"].as_str()?).ok()?;
                re.is_match(tag).then_some(&entry["rule"])
            })
        }),
        tag @ (Value::Number(_) | Value::Bool(_)) => shape["tags"].get(tag.to_string()),
        _ => None,
    }
}

#[allow(dead_code)] // Only schemas with tagged unions use this.
pub(super) fn serialize_variant<S: serde::Serializer, T: Serialize>(
    name: &str,
    index: usize,
    item: &T,
    serializer: S,
) -> Result<S::Ok, S::Error> {
    let value = serde_json::to_value(item).map_err(serde::ser::Error::custom)?;
    let shape = &types()[name];
    if shape["tagged"] == true && tag(shape, &value) != shape["variants"].get(index) {
        return Err(serde::ser::Error::custom(
            "wrong discriminator for selected union variant",
        ));
    }
    value.serialize(serializer)
}

// When multiple candidates fit, preserve the original JSON rather than
// dropping properties by deserializing into the first matching struct.
#[allow(dead_code)] // Only generated when the API contains unions.
pub(super) fn variant(name: &str, value: &Value) -> Option<usize> {
    let shape = &types()[name];
    let variants = array(&shape["variants"]);
    if let Some(rule) = tag(shape, value) {
        return variants.iter().position(|v| v == rule);
    }
    if shape["tagged"] == true {
        return None;
    }
    let mut matched = variants.iter().enumerate().filter(|(_, rule)| {
        let mut candidate = value.clone();
        check(&mut candidate, rule, false, 0).is_ok()
    });
    let (index, _) = matched.next()?;
    matched.next().is_none().then_some(index)
}
