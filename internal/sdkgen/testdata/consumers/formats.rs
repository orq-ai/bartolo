use formats_sdk::*;
use futures_util::StreamExt;

#[tokio::test]
async fn wire_formats() -> Result<(), Error> {
    let client = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .credential("project", "project")
        .credential("token", "token")
        .credential("session", "session")
        .credential("basic", "user:pass")
        .build()?;
    let basic = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .credential("project", "incomplete")
        .credential("basic", "user:pass")
        .build()?;
    basic.private().send().await?;
    assert_eq!(
        client
            .save(ClientSaveParams::new(b"file\0data".to_vec()))
            .send()
            .await?,
        "ok"
    );
    assert_eq!(
        client
            .save_text(ClientSaveTextParams::new("café"))
            .send()
            .await?,
        "ok"
    );
    let params = LegacySubmitParams::new("a/b", Input::new("demo").silent(false))
        .id2(7)
        .id3("header")
        .stage("blue")
        .parts(vec!["a".into(), "b".into()])
        .filter([("part".to_string(), 42)].into());
    let result = client.legacy().submit(params).send().await?;
    let LegacySubmitResult::Status201(job) = result else {
        panic!("wrong status variant")
    };
    assert_eq!(job.api_key.as_deref(), Some("a"));
    assert_eq!(job.api_key2.as_deref(), Some("b"));
    assert_eq!(job.job_kind.as_deref(), Some("batch"));
    let mut pages = client.search_pages(ClientSearchParams::default());
    assert_eq!(pages.next().await.unwrap()?.next_cursor, Presence::Null);
    assert!(pages.next().await.is_none());
    let input = WatchRequest::default().stream(false).channel("logs");
    let mut events = client
        .watch_stream(ClientWatchStreamParams::default().body(input.clone()))
        .send()
        .await?;
    assert_eq!(events.next().await.unwrap()?.data.id, "stream");
    drop(events);
    let result = client
        .watch(ClientWatchParams::default().body(input))
        .send()
        .await?;
    assert_eq!(result.id, "snapshot");
    let mut frames = client.frames_stream().send().await?;
    let frame = frames.next().await.unwrap()?;
    assert_eq!(frame.id.as_deref(), Some("x"));
    assert_eq!(frame.data.id, "job");
    let mut payloads = client.payloads_stream().send().await?;
    assert_eq!(payloads.next().await.unwrap()?.data.data.id, "nested");
    Ok(())
}
