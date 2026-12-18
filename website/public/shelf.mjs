// Optional local API for the Bartolo quickstart. Run with Node.js 20 or newer.
import { createServer } from "node:http";

const books = [{ id: "42", title: "The Left Hand of Darkness" }];
const server = createServer(async (req, res) => {
  function reply(status, body) {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body) + "\n");
  }

  let url;
  try {
    url = new URL(req.url, "http://127.0.0.1:8080");
  } catch {
    return reply(400, { error: "Invalid URL" });
  }
  const { pathname, searchParams } = url;
  if (req.method === "GET" && pathname === "/books") {
    const limit = Number(searchParams.get("limit") ?? 100);
    if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
      return reply(400, { error: "Use a limit between 1 and 100" });
    }
    return reply(200, books.slice(0, limit));
  }
  if (req.method === "POST" && pathname === "/books") {
    let payload = "";
    try {
      for await (const chunk of req.setEncoding("utf8")) {
        payload += chunk;
        if (payload.length > 16384) return reply(413, { error: "Body too large" });
      }
      const { title } = JSON.parse(payload);
      if (typeof title !== "string") return reply(400, { error: "Missing title" });
      const book = { id: String(42 + books.length), title };
      books.push(book);
      return reply(201, book);
    } catch {
      return reply(400, { error: "Invalid JSON" });
    }
  }
  if (req.method === "GET") {
    const book = books.find(({ id }) => pathname === `/books/${id}`);
    if (book) return reply(200, book);
  }
  reply(404, { error: "Not found" });
});
server.listen(8080, "127.0.0.1", () => console.log("Shelf API on http://127.0.0.1:8080"));
