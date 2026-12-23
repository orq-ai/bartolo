use super::runtime::{Error, ResponseStream};
use super::schema::validate;
use serde::de::DeserializeOwned;
use serde_json::{json, Value};

#[derive(Default)]
struct Frame {
    lines: Vec<String>,
    event: Option<String>,
    id: Option<String>,
    retry: Option<u64>,
    done: bool,
}

impl Frame {
    fn line(&mut self, line: &str, content: &Value) -> Result<Option<Value>, Error> {
        let rule = &content["type"];
        if content["encoding"] == "json-lines" {
            if line.trim().is_empty() {
                return Ok(None);
            }
            let mut item = serde_json::from_str(line).map_err(|_| Error::Decode)?;
            validate(&mut item, rule, false)?;
            return Ok(Some(item));
        }
        if !line.is_empty() {
            let (field, value) = line.split_once(':').unwrap_or((line, ""));
            let value = value.strip_prefix(' ').unwrap_or(value);
            match field {
                "data" => self.lines.push(value.to_string()),
                "event" => self.event = Some(value.to_string()),
                "id" if !value.contains('\0') => self.id = Some(value.to_string()),
                "retry" => self.retry = value.parse().ok(),
                _ => {}
            }
            return Ok(None);
        }
        let event = self.event.take();
        let retry = self.retry.take();
        if self.lines.is_empty() {
            return Ok(None);
        }
        let text = self.lines.join("\n");
        self.lines.clear();
        if content["sentinel"].as_str() == Some(text.as_str()) {
            self.done = true;
            return Ok(None);
        }
        let mut data = match serde_json::from_str(&text) {
            Ok(v) => v,
            Err(_) if rule["kind"] == "string" || rule["kind"] == "any" => Value::String(text),
            Err(_) => return Err(Error::Decode),
        };
        let envelope = content["envelope"] == true;
        if !envelope {
            validate(&mut data, rule, false)?;
        }
        let mut frame = json!({"data":data});
        if let Some(name) = event {
            frame["event"] = json!(name);
        }
        if let Some(id) = &self.id {
            frame["id"] = json!(id);
        }
        if let Some(ms) = retry {
            frame[if envelope { "retry" } else { "retry_ms" }] = json!(ms);
        }
        if envelope {
            validate(&mut frame, rule, false)?;
        }
        Ok(Some(frame))
    }
}

pub(super) fn decode<T: DeserializeOwned + Send + 'static>(
    mut response: reqwest::Response,
    content: &'static Value,
) -> ResponseStream<T> {
    Box::pin(async_stream::try_stream! {
        let mut buffer = Vec::new();
        let mut frame = Frame::default();
        loop {
            let chunk = response.chunk().await?;
            match &chunk {
                Some(bytes) => buffer.extend_from_slice(bytes),
                None => buffer.extend_from_slice(b"\n\n"),
            }
            let mut consumed = 0;
            while let Some(end) = buffer[consumed..].iter().position(|b| *b == b'\n') {
                let line = std::str::from_utf8(&buffer[consumed..consumed + end])
                    .map_err(|_| Error::Decode)?;
                consumed += end + 1;
                if let Some(item) = frame.line(line.trim_end_matches('\r'), content)? {
                    let decoded = serde_json::from_value(item).map_err(|_| Error::Decode)?;
                    yield decoded;
                }
                if frame.done {
                    break;
                }
            }
            if chunk.is_none() || frame.done {
                break;
            }
            buffer.drain(..consumed);
        }
    })
}
