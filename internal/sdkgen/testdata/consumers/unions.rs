use unions_sdk::*;

#[tokio::test]
async fn unions() -> Result<(), Error> {
    let client = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .build()?;
    let message = Message::new(
        Pet::Dog(Box::new(Dog::new("dog", "Spot"))),
        vec![
            Scalar::String("seven".into()),
            Scalar::Integer(7),
            Scalar::Boolean(false),
        ],
        Units::Hours(Box::new(Hours::new(HoursUnit::Hour, 2))),
        ByName::Dog(Box::new(Dog::new("Dog", "Scout"))),
        Detail::Score(Box::new(Score::new(42))),
        Tool::ProviderTool(Box::new(ProviderTool::new("openai:web_search"))),
        "red".into(),
    );
    let result = client
        .messages()
        .echo(MessagesEchoParams::new(message))
        .send()
        .await?;
    let Pet::Cat(cat) = result.pet else {
        panic!("expected cat")
    };
    assert_eq!(cat.tag, "kitten");
    assert_eq!(result.color, "#ff0000");
    let friends = cat.friends.unwrap();
    assert!(matches!(&friends[0], Pet::Dog(d) if d.name == "Jo"));
    assert!(matches!(&friends[1], Pet::Unknown(v) if v["future"] == true));
    assert!(matches!(result.implicit, ByName::Dog(p) if p.name == "Scout"));
    assert!(matches!(result.units, Units::Hours(u) if u.amount == 2));
    assert!(matches!(result.detail, Detail::Score(s) if s.points == 42));
    assert!(matches!(&result.values[0], Scalar::String(s) if s == "seven"));
    assert!(matches!(result.values[1], Scalar::Integer(7)));
    assert!(matches!(result.values[2], Scalar::Boolean(false)));
    assert!(matches!(result.tool, Tool::ProviderTool(t) if t.kind == "openai:web_search"));
    let future = client.messages().future().send().await?;
    assert!(matches!(future, Pet::Unknown(v) if v["future"] == true));
    assert!(serde_json::to_value(Pet::Dog(Box::new(Dog::new("cat", "Spot")))).is_err());
    Ok(())
}
