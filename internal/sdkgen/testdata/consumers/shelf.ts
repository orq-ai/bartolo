import { Client, type Book } from "./src/index.js";
declare const process: { env: { SDK_URL: string } };

async function check() {
  const client = new Client({ serverURL: process.env.SDK_URL });
  const featured: Book = await client.books.featured();
  if (featured.id !== "b1" || featured.title !== "Dune") throw Error("wrong book");
}

void check();
