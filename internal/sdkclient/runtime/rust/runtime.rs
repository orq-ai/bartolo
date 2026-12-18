use super::client::{error_body, ApiErrorBody};
use super::schema::{array, schema, types, validate};
use super::stream;
use base64::Engine;
use futures_util::{stream::BoxStream, StreamExt};
use percent_encoding::{utf8_percent_encode, AsciiSet, NON_ALPHANUMERIC};
use reqwest::{header::HeaderMap, multipart, Method, Response, Url};
use serde::{de::DeserializeOwned, Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashSet};
use std::marker::PhantomData;
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime};

pub type ResponseStream<T> = BoxStream<'static, Result<T, Error>>;
pub type StreamRequest<T> = Request<T, StreamMode>;
pub type DownloadRequest = Request<Vec<u8>, BinaryMode>;

pub enum StreamMode {}
pub enum BinaryMode {}

#[derive(Debug, Deserialize)]
pub struct ServerEvent<T> {
    pub data: T,
    pub event: Option<String>,
    pub id: Option<String>,
    pub retry_ms: Option<u64>,
}

pub struct ApiError {
    pub status: u16,
    pub headers: HeaderMap,
    pub body: Vec<u8>,
    pub detail: Option<ApiErrorBody>,
}

pub enum Error {
    Validation(String),
    Transport,
    Timeout,
    Decode,
    Api(Box<ApiError>),
}

// A URL can contain credentials. Do not include request URLs, headers or
// response bodies in automatic error reports.
impl std::fmt::Display for Error {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Validation(reason) => write!(f, "Validation failed: {reason}"),
            Self::Transport => write!(f, "HTTP request failed"),
            Self::Timeout => write!(f, "Request timed out"),
            Self::Decode => write!(f, "Invalid response body"),
            Self::Api(err) => write!(f, "API returned HTTP {}", err.status),
        }
    }
}

impl std::fmt::Debug for Error {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        std::fmt::Display::fmt(self, f)
    }
}

impl std::error::Error for Error {}

impl From<reqwest::Error> for Error {
    fn from(error: reqwest::Error) -> Self {
        if error.is_timeout() {
            Self::Timeout
        } else {
            Self::Transport
        }
    }
}

type Credential = Arc<dyn Fn() -> String + Send + Sync>;

#[derive(Default)]
pub struct ClientBuilder {
    server: Option<String>,
    http: Option<reqwest::Client>,
    api_key: Option<Credential>,
    credentials: BTreeMap<String, Credential>,
    headers: BTreeMap<String, String>,
    timeout: Option<Duration>,
    retries: Option<usize>,
}

impl ClientBuilder {
    pub fn base_url(mut self, server: impl Into<String>) -> Self {
        self.server = Some(server.into());
        self
    }

    pub fn http_client(mut self, client: reqwest::Client) -> Self {
        self.http = Some(client);
        self
    }

    pub fn api_key(mut self, token: impl Into<String>) -> Self {
        let token = token.into();
        self.api_key = Some(Arc::new(move || token.clone()));
        self
    }

    pub fn bearer_token(self, token: impl Into<String>) -> Self {
        self.api_key(token)
    }

    pub fn credential(self, scheme: impl Into<String>, value: impl Into<String>) -> Self {
        let value = value.into();
        self.credential_fn(scheme, move || value.clone())
    }

    pub fn credential_fn(
        mut self,
        scheme: impl Into<String>,
        value: impl Fn() -> String + Send + Sync + 'static,
    ) -> Self {
        self.credentials.insert(scheme.into(), Arc::new(value));
        self
    }

    pub fn header(mut self, name: impl Into<String>, value: impl Into<String>) -> Self {
        self.headers.insert(name.into(), value.into());
        self
    }

    pub fn timeout(mut self, timeout: Duration) -> Self {
        self.timeout = Some(timeout);
        self
    }

    pub fn retries(mut self, retries: usize) -> Self {
        self.retries = Some(retries);
        self
    }

    pub(super) fn finish(mut self) -> Result<Transport, Error> {
        let server = self
            .server
            .take()
            .unwrap_or_else(|| text(&schema()["server"]).into());
        let invalid = || Error::Validation("set base_url to an HTTP(S) base URL".into());
        let url = Url::parse(&server).map_err(|_| invalid())?;
        if !matches!(url.scheme(), "http" | "https")
            || !url.has_host()
            || !url.username().is_empty()
            || url.password().is_some()
            || url.query().is_some()
            || url.fragment().is_some()
        {
            return Err(invalid());
        }
        let http = match self.http.take() {
            Some(client) => client,
            None => reqwest::Client::builder()
                .redirect(reqwest::redirect::Policy::none())
                .build()?,
        };
        Ok(Transport(Arc::new(Inner {
            server: url.as_str().trim_end_matches('/').into(),
            http,
            config: self,
        })))
    }
}

struct Inner {
    server: String,
    http: reqwest::Client,
    config: ClientBuilder,
}

#[derive(Clone)]
pub(super) struct Transport(Arc<Inner>);

pub struct Request<T, Mode = ()> {
    transport: Transport,
    key: &'static str,
    op: &'static Value,
    args: Result<Value, Error>,
    headers: BTreeMap<String, String>,
    timeout: Option<Duration>,
    retries: Option<usize>,
    parts: BTreeMap<String, multipart::Part>,
    output: PhantomData<(T, Mode)>,
}

impl<T, Mode> Request<T, Mode> {
    #[allow(dead_code)] // All operations may be excluded by language overrides.
    pub(super) fn new(client: &Transport, key: &'static str, args: impl Serialize) -> Self {
        Self {
            transport: client.clone(),
            key,
            op: &schema()["operations"][key],
            args: serde_json::to_value(args)
                .map_err(|_| Error::Validation("invalid parameters".into())),
            headers: BTreeMap::new(),
            timeout: None,
            retries: None,
            parts: BTreeMap::new(),
            output: PhantomData,
        }
    }

    pub fn header(mut self, key: impl Into<String>, value: impl Into<String>) -> Self {
        self.headers.insert(key.into(), value.into());
        self
    }

    pub fn timeout(mut self, timeout: Duration) -> Self {
        self.timeout = Some(timeout);
        self
    }

    pub fn retries(mut self, retries: usize) -> Self {
        self.retries = Some(retries);
        self
    }

    /// Replace a multipart field with a streaming part. Such requests are never replayed.
    pub fn part(mut self, wire_name: impl Into<String>, part: multipart::Part) -> Self {
        self.parts.insert(wire_name.into(), part);
        self
    }

    pub fn build(mut self) -> Result<reqwest::Request, Error> {
        self.prepare()
    }

    fn prepare(&mut self) -> Result<reqwest::Request, Error> {
        let inner = &self.transport.0;
        let config = &inner.config;
        let args = self
            .args
            .as_mut()
            .map_err(|_| Error::Validation("invalid parameters".into()))?;
        let mut wire = Wire::new(self.op, config)?;
        for p in array(&self.op["params"]) {
            let Some(v) = args.get_mut(text(&p["key"])) else {
                if p["required"] == true {
                    return Err(Error::Validation("missing required parameter".into()));
                }
                continue;
            };
            validate(v, &p["type"], true)?;
            wire.parameter(p, v)?;
        }
        wire.authorize(self.op, config)?;
        if !wire.cookies.is_empty() {
            wire.headers.insert(
                reqwest::header::COOKIE,
                wire.cookies
                    .join("; ")
                    .parse()
                    .map_err(|_| Error::Validation("invalid cookie".into()))?,
            );
        }
        let method = Method::from_bytes(text(&self.op["method"]).as_bytes())
            .map_err(|_| Error::Validation("invalid method".into()))?;
        let url = format!("{}{}", inner.server, wire.path);
        let mut request = inner.http.request(method, url).headers(wire.headers);
        if !wire.query.is_empty() {
            request = request.query(&wire.query);
        }
        if self.op["stream"] == true {
            // args is a private serialized copy, never the caller's object.
            if args["body"].is_null() {
                args["body"] = json!({});
            }
            args["body"]["stream"] = Value::Bool(true);
        }
        if let Some(value) = args.get_mut("body") {
            let content = &self.op["body"];
            validate(value, &content["type"], true)?;
            request = encode(request, content, value, &mut self.parts)?;
        }
        if !self.parts.is_empty() {
            return Err(Error::Validation("unknown multipart field".into()));
        }
        let timeout = self.timeout.or(config.timeout).unwrap_or_else(|| {
            Duration::from_millis(
                self.op["timeout"]
                    .as_u64()
                    .unwrap_or_else(|| schema()["timeout"].as_u64().unwrap()),
            )
        });
        if !timeout.is_zero() {
            request = request.timeout(timeout);
        }
        let mut request = request
            .build()
            .map_err(|_| Error::Validation("invalid HTTP request".into()))?;
        for (k, v) in &self.headers {
            set_header(request.headers_mut(), k, v)?;
        }
        Ok(request)
    }

    async fn execute(&mut self) -> Result<Response, Error> {
        let mut request = self.prepare()?;
        let inner = &self.transport.0;
        let budget = request.timeout().copied();
        let start = Instant::now();
        let safe = matches!(
            *request.method(),
            Method::GET | Method::OPTIONS | Method::HEAD | Method::PUT | Method::DELETE
        ) || request.headers().contains_key("idempotency-key");
        let retries = self
            .retries
            .or(inner.config.retries)
            .unwrap_or_else(|| schema()["retries"].as_u64().unwrap() as usize);
        for attempt in 0..=retries {
            if let Some(budget) = budget {
                *request.timeout_mut() =
                    Some(budget.checked_sub(start.elapsed()).ok_or(Error::Timeout)?);
            }
            let retry = if safe && attempt < retries {
                request.try_clone()
            } else {
                None
            };
            let mut delay = Duration::from_millis(100 << attempt.min(6));
            match inner.http.execute(request).await {
                Ok(response) if response.status().is_success() => return Ok(response),
                Ok(response) => {
                    let status = response.status().as_u16();
                    if retry.is_none() || !matches!(status, 408 | 429 | 500 | 502 | 503 | 504) {
                        return Err(api_error(response, self.key, self.op).await);
                    }
                    if let Some(header) = response
                        .headers()
                        .get("retry-after")
                        .and_then(|v| v.to_str().ok())
                    {
                        delay = retry_after(header).unwrap_or(delay);
                    }
                }
                Err(error) if retry.is_none() || error.is_timeout() => return Err(error.into()),
                Err(_) => {}
            }
            request = retry.ok_or(Error::Transport)?;
            if budget.is_some_and(|max| delay >= max.saturating_sub(start.elapsed())) {
                return Err(Error::Timeout);
            }
            tokio::time::sleep(delay).await;
        }
        Err(Error::Transport)
    }
}

fn retry_after(value: &str) -> Option<Duration> {
    if let Ok(seconds) = value.parse() {
        return Some(Duration::from_secs(seconds));
    }
    httpdate::parse_http_date(value)
        .ok()?
        .duration_since(SystemTime::now())
        .ok()
}

fn text(v: &Value) -> &str {
    v.as_str().unwrap_or_default()
}

fn scalar(v: &Value) -> String {
    v.as_str()
        .map(str::to_owned)
        .unwrap_or_else(|| v.to_string())
}

const COMPONENT: &AsciiSet = &NON_ALPHANUMERIC
    .remove(b'-')
    .remove(b'.')
    .remove(b'_')
    .remove(b'~');

fn escape(s: &str) -> String {
    utf8_percent_encode(s, COMPONENT).to_string()
}

fn set_header(headers: &mut HeaderMap, key: &str, value: &str) -> Result<(), Error> {
    let bad = |_| Error::Validation("invalid header name".into());
    let name = reqwest::header::HeaderName::from_bytes(key.as_bytes()).map_err(bad)?;
    let value = value
        .parse()
        .map_err(|_| Error::Validation("invalid header value".into()))?;
    headers.insert(name, value);
    Ok(())
}

struct Wire {
    path: String,
    query: Vec<(String, String)>,
    headers: HeaderMap,
    cookies: Vec<String>,
}

impl Wire {
    fn new(op: &Value, config: &ClientBuilder) -> Result<Self, Error> {
        let mut headers = HeaderMap::new();
        set_header(&mut headers, "user-agent", text(&schema()["userAgent"]))?;
        if let Some(accept) = op["accept"].as_str() {
            set_header(&mut headers, "accept", accept)?;
        }
        for (k, v) in &config.headers {
            set_header(&mut headers, k, v)?;
        }
        Ok(Self {
            path: text(&op["path"]).into(),
            headers,
            query: Vec::new(),
            cookies: Vec::new(),
        })
    }

    fn put(&mut self, location: &str, key: &str, value: String) -> Result<(), Error> {
        match location {
            "header" => set_header(&mut self.headers, key, &value)?,
            "cookie" => self
                .cookies
                .push(format!("{}={}", escape(key), escape(&value))),
            "query" => self.query.push((key.into(), value)),
            "path" => {
                if matches!(value.as_str(), "." | "..") {
                    return Err(Error::Validation("invalid path segment".into()));
                }
                self.path = self.path.replace(&format!("{{{key}}}"), &escape(&value));
            }
            _ => return Err(Error::Validation("unknown parameter location".into())),
        }
        Ok(())
    }

    fn parameter(&mut self, p: &Value, v: &Value) -> Result<(), Error> {
        let key = text(&p["name"]);
        let loc = text(&p["in"]);
        let style = text(&p["style"]);
        let expand = p["explode"] == true && matches!(loc, "cookie" | "query");
        let value = match v {
            Value::Array(items) if expand => {
                for item in items {
                    self.put(loc, key, scalar(item))?;
                }
                return Ok(());
            }
            Value::Array(items) => {
                let separator = match style {
                    "pipeDelimited" => "|",
                    "spaceDelimited" => " ",
                    _ => ",",
                };
                items.iter().map(scalar).collect::<Vec<_>>().join(separator)
            }
            Value::Object(map) if expand || style == "deepObject" => {
                for (name, item) in map {
                    if style == "deepObject" {
                        self.put(loc, &format!("{key}[{name}]"), scalar(item))?;
                    } else {
                        self.put(loc, name, scalar(item))?;
                    }
                }
                return Ok(());
            }
            Value::Object(map) => {
                let sep = if p["explode"] == true { "=" } else { "," };
                map.iter()
                    .map(|(k, v)| format!("{k}{sep}{}", scalar(v)))
                    .collect::<Vec<_>>()
                    .join(",")
            }
            _ => scalar(v),
        };
        self.put(loc, key, value)
    }

    fn authorize(&mut self, op: &Value, config: &ClientBuilder) -> Result<(), Error> {
        let choices = array(&op["security"]);
        for group in choices.iter().map(array).filter(|g| !g.is_empty()) {
            let provider = |id: &str| {
                config.credentials.get(id).or({
                    if group.len() == 1 {
                        config.api_key.as_ref()
                    } else {
                        None
                    }
                })
            };
            if !group
                .iter()
                .all(|c| c["in"].is_string() && provider(text(&c["id"])).is_some())
            {
                continue;
            }
            for c in group {
                let token = provider(text(&c["id"])).unwrap()();
                if token.is_empty() {
                    return Err(Error::Validation("empty credential".into()));
                }
                let value = match text(&c["scheme"]) {
                    "Basic" => format!(
                        "Basic {}",
                        base64::engine::general_purpose::STANDARD.encode(token)
                    ),
                    "Bearer" => format!("Bearer {token}"),
                    _ => token,
                };
                self.put(text(&c["in"]), text(&c["name"]), value)?;
            }
            return Ok(());
        }
        if choices.is_empty() || choices.iter().any(|c| array(c).is_empty()) {
            Ok(())
        } else {
            Err(Error::Validation("missing required credentials".into()))
        }
    }
}

fn binary(v: &Value) -> Result<Vec<u8>, Error> {
    serde_json::from_value(v.clone()).map_err(|_| Error::Validation("expected binary data".into()))
}

fn encode(
    mut request: reqwest::RequestBuilder,
    content: &Value,
    value: &Value,
    parts: &mut BTreeMap<String, multipart::Part>,
) -> Result<reqwest::RequestBuilder, Error> {
    let encoding = text(&content["encoding"]);
    if encoding != "multipart" {
        if !parts.is_empty() {
            return Err(Error::Validation("expected multipart request".into()));
        }
        request = request.header("content-type", text(&content["media"]));
    }
    Ok(match encoding {
        "binary" => request.body(binary(value)?),
        "text" => request.body(scalar(value)),
        "form" | "multipart" => {
            let mut fields = Vec::<(&str, String)>::new();
            let mut form = multipart::Form::new();
            let shape = &types()[text(&content["type"]["kind"])];
            let object = value
                .as_object()
                .ok_or_else(|| Error::Validation("expected form object".into()))?;
            for (name, item) in object {
                if let Some(part) = parts.remove(name) {
                    form = form.part(name.clone(), part);
                    continue;
                }
                let field = array(&shape["fields"]).iter().find(|f| f["wire"] == *name);
                let rule = field.map(|f| &f["type"]).unwrap_or(&Value::Null);
                let (items, kind) = if rule["kind"] == "array" {
                    (array(item), &rule["item"]["kind"])
                } else {
                    (std::slice::from_ref(item), &rule["kind"])
                };
                for v in items {
                    if encoding == "form" {
                        fields.push((name, scalar(v)));
                    } else if kind == "binary" {
                        let part = multipart::Part::bytes(binary(v)?).file_name(name.clone());
                        form = form.part(name.clone(), part);
                    } else {
                        form = form.text(name.clone(), scalar(v));
                    }
                }
            }
            if encoding == "form" {
                request.form(&fields)
            } else {
                request.multipart(form)
            }
        }
        _ => request.json(value),
    })
}

fn representation(choices: &Value, status: u16) -> Option<(&str, &Value)> {
    let choices = choices.as_object()?;
    [
        status.to_string(),
        format!("{}XX", status / 100),
        "default".to_owned(),
    ]
    .iter()
    .find_map(|s| choices.get_key_value(s).map(|(k, v)| (k.as_str(), v)))
}

fn as_json(bytes: &[u8], content: &Value) -> Result<Value, Error> {
    if content.is_null() {
        return Ok(Value::Null);
    }
    match text(&content["encoding"]) {
        "text" => std::str::from_utf8(bytes)
            .map(|s| Value::String(s.into()))
            .map_err(|_| Error::Decode),
        "binary" => Ok(json!(bytes)),
        _ => serde_json::from_slice(bytes).map_err(|_| Error::Decode),
    }
}

async fn api_error(mut response: Response, key: &str, op: &Value) -> Error {
    let status = response.status().as_u16();
    let mut body = Vec::new();
    const LIMIT: usize = 64 * 1024;
    while let Ok(Some(chunk)) = response.chunk().await {
        body.extend_from_slice(&chunk[..chunk.len().min(LIMIT - body.len())]);
        if body.len() == LIMIT {
            break;
        }
    }
    let detail = representation(&op["errors"], status).and_then(|(code, content)| {
        let mut value = as_json(&body, content).ok()?;
        validate(&mut value, &content["type"], false).ok()?;
        error_body(key, code, value)
    });
    Error::Api(Box::new(ApiError {
        status,
        headers: response.headers().clone(),
        body,
        detail,
    }))
}

impl<T: DeserializeOwned> Request<T> {
    pub async fn send(mut self) -> Result<T, Error> {
        let value = self.fetch().await?;
        serde_json::from_value(value).map_err(|_| Error::Decode)
    }

    async fn fetch(&mut self) -> Result<Value, Error> {
        let response = self.execute().await?;
        let results = &self.op["results"];
        let Some((code, content)) = representation(results, response.status().as_u16()) else {
            return if results.as_object().is_some_and(|r| r.is_empty()) {
                Ok(Value::Null)
            } else {
                Err(Error::Decode)
            };
        };
        let mut data = as_json(&response.bytes().await?, content)?;
        validate(&mut data, &content["type"], false)?;
        if results
            .as_object()
            .is_some_and(|r| r.len() > 1 && r.values().any(|v| !v.is_null()))
        {
            let key = format!("Status{code}");
            return if content.is_null() {
                Ok(Value::String(key))
            } else {
                Ok(json!({(key):data}))
            };
        }
        Ok(data)
    }

    #[allow(dead_code)]
    pub(super) fn pages(mut self) -> ResponseStream<T>
    where
        T: Send + 'static,
    {
        Box::pin(async_stream::try_stream! {
            let page = &self.op["page"];
            let key = text(&page["cursor"]);
            let mut seen = HashSet::new();
            if let Ok(args) = &self.args {
                if page["before"].as_str().is_some_and(|k| args.get(k).is_some()) {
                    Err(Error::Validation("forward pagination cannot use ending_before".into()))?;
                }
                if let Some(initial) = args[key].as_str() {
                    seen.insert(initial.to_owned());
                }
            }
            loop {
                let value = self.fetch().await?;
                let more = value[text(&page["more"])].as_bool();
                let next = if let Some(name) = page["next"].as_str() {
                    value[name].as_str()
                } else if more == Some(true) {
                    array(&value[text(&page["items"])])
                        .last()
                        .and_then(|v| v[text(&page["id"])].as_str())
                } else {
                    None
                }.unwrap_or_default().to_owned();
                let result = serde_json::from_value(value).map_err(|_| Error::Decode)?;
                yield result;
                if more == Some(false) || (more.is_none() && next.is_empty()) {
                    break;
                }
                if next.is_empty() || !seen.insert(next.clone()) {
                    Err(Error::Validation("missing or repeated pagination cursor".into()))?;
                }
                if let Ok(args) = &mut self.args {
                    args[key] = Value::String(next);
                }
            }
        })
    }
}

impl<T: DeserializeOwned + Send + 'static> StreamRequest<T> {
    pub async fn send(mut self) -> Result<ResponseStream<T>, Error> {
        let response = self.execute().await?;
        let (_, content) =
            representation(&self.op["results"], response.status().as_u16()).ok_or(Error::Decode)?;
        Ok(stream::decode(response, content))
    }
}

impl DownloadRequest {
    pub async fn send(mut self) -> Result<ResponseStream<Vec<u8>>, Error> {
        let response = self.execute().await?;
        Ok(Box::pin(response.bytes_stream().map(|chunk| {
            chunk.map(|bytes| bytes.to_vec()).map_err(Into::into)
        })))
    }

    pub async fn bytes(mut self) -> Result<Vec<u8>, Error> {
        Ok(self.execute().await?.bytes().await?.to_vec())
    }
}
