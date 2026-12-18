use futures_util::StreamExt;
use orq_sdk::*;

#[tokio::test]
async fn orq_api() -> Result<(), Error> {
    let client = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .bearer_token("local")
        .build()?;
    let mut pages = client
        .agents()
        .list_pages(AgentsListParams::new().limit(1.0));
    let mut keys = Vec::new();
    while let Some(page) = pages.next().await {
        keys.extend(page?.data.into_iter().map(|agent| agent.key));
    }
    assert_eq!(keys, ["alpha", "beta"]);

    let input = CreateResponseRequestInput::String("hello".into());
    let body = CreateResponseRequest::new("example", input);
    let responses = client.router().responses();
    let mut events = responses
        .create_stream(RouterResponsesCreateStreamParams::new(body.clone()))
        .send()
        .await?;
    let event = events.next().await.unwrap()?;
    assert_eq!(event.event.as_deref(), Some("response.output_text.delta"));
    assert_eq!(event.data.additional_properties["delta"], "hi");
    assert!(events.next().await.is_none());
    let reply = responses
        .create(RouterResponsesCreateParams::new(body))
        .send()
        .await?;
    assert_eq!(reply.id, "r1");
    assert!(matches!(reply.incomplete_details, Nullable::Null));
    Ok(())
}
