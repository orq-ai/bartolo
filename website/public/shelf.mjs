// Optional, in-memory API for the Bartolo guides. Run with Node.js 20 or newer.
import { createServer } from "node:http";

const books = new Map([["42", { id: "42", title: "The Left Hand of Darkness" }]]);
const requests = new Map();
let next = 43;
const server = createServer(async (req, res) => {
  function reply(status, body) {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(body === undefined ? undefined : JSON.stringify(body) + "\n");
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
    return reply(200, Array.from(books.values()).slice(0, limit));
  }
  const id = /^\/books\/(\d+)$/.exec(pathname)?.[1];
  const book = pathname === "/featured" ? books.values().next().value : books.get(id);
  if (req.method === "GET" && book) return reply(200, book);
  if (req.method === "DELETE" && id && books.delete(id)) return reply(204);
  const create = req.method === "POST" && pathname === "/books";
  if (create || (req.method === "PATCH" && id && book)) {
    let payload = "";
    try {
      for await (const chunk of req.setEncoding("utf8")) {
        payload += chunk;
        if (payload.length > 16384) return reply(413, { error: "Body too large" });
      }
      const fields = JSON.parse(payload);
      if (typeof fields?.title !== "string" || !fields.title) return reply(400, { error: "Missing title" });
      const key = create && req.headers["idempotency-key"];
      if (key && requests.has(key)) return reply(201, requests.get(key));
      const result = create ? { id: String(next++) } : { ...book };
      for (const field of ["title", "edition", "tags", "details", "access"]) {
        if (fields[field] === null) delete result[field];
        else if (fields[field] !== undefined) result[field] = fields[field];
      }
      books.set(result.id, result);
      if (key) requests.set(key, result);
      return reply(create ? 201 : 200, result);
    } catch {
      return reply(400, { error: "Invalid JSON" });
    }
  }
  reply(404, { error: "Not found" });
});
server.listen(8080, "127.0.0.1", () => console.log("Shelf API on http://127.0.0.1:8080"));
