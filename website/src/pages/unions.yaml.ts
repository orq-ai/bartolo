import type { APIRoute } from "astro";
import { readFile } from "node:fs/promises";

// Serve exactly the schema exercised by each language's consumer tests.
export const GET: APIRoute = async () => {
  const schema = await readFile("../internal/sdkgen/testdata/unions.yaml", "utf8");
  return new Response(schema, { headers: { "Content-Type": "application/yaml" } });
};
