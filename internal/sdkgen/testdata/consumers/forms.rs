use forms_sdk::*;

#[tokio::test]
async fn validation() -> Result<(), Error> {
    let client = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .api_key("optional")
        .build()?;
    let body = Input::new(Default::default(), vec!["a".into()]);
    for attempts in [0, 3, 8] {
        let request = client
            .forms()
            .submit(FormsSubmitParams::new(body.clone()).attempts(attempts));
        assert!(matches!(request.send().await, Err(Error::Validation(_))));
    }
    for items in [vec![], vec!["1".into()], vec!["a".into(); 3]] {
        let input = Input::new(Default::default(), items);
        let request = client
            .forms()
            .submit(FormsSubmitParams::new(input).attempts(4));
        assert!(matches!(request.send().await, Err(Error::Validation(_))));
    }
    client
        .forms()
        .submit(FormsSubmitParams::new(body).attempts(4))
        .send()
        .await
}
