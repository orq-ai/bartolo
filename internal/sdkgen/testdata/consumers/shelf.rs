use shelf_sdk::*;

#[tokio::test]
async fn featured() -> Result<(), Error> {
    let client = Client::builder()
        .base_url(std::env::var("SDK_URL").unwrap())
        .build()?;
    let book: Book = client.books().featured().send().await?;
    assert_eq!(book.id, "b1");
    assert_eq!(book.title, "Dune");
    Ok(())
}
