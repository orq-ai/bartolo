use futures_util::StreamExt;
use serde_json::json;
use widgets_sdk::*;

#[test]
fn round_trips() {
    assert!(serde_json::from_value::<Patch>(json!({})).is_err());
    let patch: Patch = serde_json::from_value(json!({"name": null})).unwrap();
    assert_eq!(patch.title, Presence::Missing);
    assert_eq!(serde_json::to_value(&patch).unwrap(), json!({"name":null}));
    let patch = patch.title(Presence::Null);
    assert_eq!(
        serde_json::to_value(&patch).unwrap(),
        json!({"name":null,"title":null})
    );
    let raw = json!({"type": "future", "v": 1});
    let shape: Shape = serde_json::from_value(raw.clone()).unwrap();
    assert!(matches!(shape, Shape::Unknown(_)));
    assert_eq!(serde_json::to_value(shape).unwrap(), raw);
    let nested: NestedList = serde_json::from_value(json!([[[]]])).unwrap();
    assert_eq!(nested.0.len(), 1);
}

#[tokio::test]
async fn api() -> Result<(), Error> {
    let endpoint = std::env::var("SDK_URL").unwrap();
    let client = Client::builder()
        .base_url(endpoint.clone())
        .credential_fn("ApiKey", || "secret".to_owned())
        .build()?;
    let item = client
        .widgets()
        .get(WidgetsGetParams::new("a b+c/d", "true"))
        .header("X-Call", "yes")
        .send()
        .await?;
    assert_eq!(item.custom(), "w+1");
    assert!(matches!(item.shape, Shape::Circle(_)));
    assert_eq!(item.kind, Kind::Unknown(json!("new-value")));
    assert_eq!(item.label, Presence::Null);
    assert_eq!(item.note, Presence::Missing);
    assert_eq!(item.source.as_deref(), Some("API"));

    let params = WidgetsListParams::default()
        .limit(2)
        .tags(vec!["a".into(), "b".into()]);
    let unauthenticated = Client::builder().base_url(endpoint).build()?;
    assert!(matches!(
        unauthenticated.widgets().list(params.clone()).build(),
        Err(Error::Validation(_))
    ));
    let mut pages = client.widgets().list_pages(params.clone());
    assert!(pages.next().await.unwrap()?.has_more);
    assert!(!pages.next().await.unwrap()?.has_more);
    assert!(pages.next().await.is_none());
    let mut repeated = client
        .widgets()
        .list_pages(params.starting_after("loop").limit(3));
    assert!(repeated.next().await.unwrap()?.has_more);
    assert!(repeated.next().await.unwrap()?.has_more);
    assert!(matches!(
        repeated.next().await,
        Some(Err(Error::Validation(_)))
    ));

    assert!(matches!(
        client
            .widgets()
            .get(WidgetsGetParams::new("malformed", "yes"))
            .send()
            .await,
        Err(Error::Validation(_))
    ));
    assert!(matches!(
        client
            .widgets()
            .get(WidgetsGetParams::new("timeout", "yes"))
            .timeout(std::time::Duration::from_secs(2))
            .send()
            .await,
        Err(Error::Timeout)
    ));
    let create = || {
        client
            .widgets()
            .create(WidgetsCreateParams::new(WidgetInput::new("retry")))
    };
    assert!(matches!(create().send().await, Err(Error::Api(err)) if err.status == 503));
    assert_eq!(
        create().header("Idempotency-Key", "once").send().await?.id,
        "w+1"
    );

    let error = client
        .widgets()
        .create(WidgetsCreateParams::new(WidgetInput::new("bad")))
        .send()
        .await
        .unwrap_err();
    assert!(!format!("{error:?}").contains("secret"));
    let Error::Api(error) = error else {
        panic!("expected API error")
    };
    assert_eq!(error.status, 422);
    assert_eq!(error.headers["x-request-id"], "request");
    let Some(ApiErrorBody::WidgetsCreate422(detail)) = error.detail else {
        panic!("expected typed validation failure")
    };
    assert_eq!(detail.fields.unwrap()["name"], "invalid");

    let mut events = client
        .widgets()
        .events()
        .stream(WidgetsEventsStreamParams::new("42"))
        .send()
        .await?;
    let event = events.next().await.unwrap()?;
    assert_eq!(event.data.type_, "café");
    assert_eq!(event.id.as_deref(), Some("42"));
    assert_eq!(event.event.as_deref(), Some("update"));
    assert_eq!(event.retry_ms, Some(200));
    assert!(events.next().await.is_none());

    let file = UploadFileRequest::new(b"file\0data".to_vec());
    let mut lines = client
        .files()
        .upload(FilesUploadParams::new(file.clone()))
        .send()
        .await?;
    assert_eq!(lines.next().await.unwrap()?.type_, "one");
    assert_eq!(lines.next().await.unwrap()?.type_, "two");
    assert!(lines.next().await.is_none());
    let bytes = client
        .files()
        .upload_download(FilesUploadDownloadParams::new(file))
        .bytes()
        .await?;
    assert_eq!(bytes, b"binary\0data");
    let file = UploadFileRequest::new(Vec::new());
    let part = reqwest::multipart::Part::bytes(b"file\0data".to_vec()).file_name("source.bin");
    client
        .files()
        .upload_download(FilesUploadDownloadParams::new(file))
        .part("file", part)
        .bytes()
        .await?;
    Ok(())
}
