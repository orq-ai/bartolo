// Compile and run exactly the same program in the reference and candidate installations.
import { strict as assert } from "node:assert";
import { Orq, HTTPClient } from "@orq-ai/node";
import { stringFromBase64, stringToBase64 } from "@orq-ai/node/lib/base64.js";
import { encodeDeepObjectQuery, encodeFormQuery } from "@orq-ai/node/lib/encodings.js";
import { env, resetEnv } from "@orq-ai/node/lib/env.js";
import { matchResponse } from "@orq-ai/node/lib/http.js";
import { json, match } from "@orq-ai/node/lib/matchers.js";
import { retry, type RetryConfig } from "@orq-ai/node/lib/retries.js";
import { safeParse } from "@orq-ai/node/lib/schemas.js";
import { resolveGlobalSecurity } from "@orq-ai/node/lib/security.js";
import { RFCDate, startCountingUnrecognized } from "@orq-ai/node/types/index.js";
import { inboundSchema } from "@orq-ai/node/types/enums.js";
import { haltIterator } from "@orq-ai/node/types/operations.js";
import { InvalidRequestError, APIError } from "@orq-ai/node/models/errors/index.js";

async function check() {
  const data = "Aragón 🌍";
  assert.equal(stringFromBase64(stringToBase64(data)), data);
  assert.equal(new RFCDate("2025-02-01").toJSON(), "2025-02-01");
  const counter = startCountingUnrecognized();
  const status = inboundSchema({ Active: "active" } as const);
  assert.equal(status.parse("future"), "future");
  assert.equal(counter.end(), 1);
  assert.equal(safeParse(3, (v) => status.parse(v), "Invalid").ok, false);
  const pages = [];
  for await (const page of haltIterator({ id: 2 })) pages.push(page.id);
  assert.deepEqual(pages, [2]);
  assert.equal(encodeFormQuery({ a: ["a b", "c+d"], empty: null }), "a=a%20b&a=c%2Bd");
  assert.equal(encodeDeepObjectQuery({ q: { v: 1 } }), "q%5Bv%5D=1");
  assert.equal(resolveGlobalSecurity({ apiKey: "Bearer key" })?.headers.Authorization, "Bearer key");
  process.env.ORQ_API_KEY = "local";
  resetEnv();
  assert.equal(env().ORQ_API_KEY, "local");
  delete process.env.ORQ_API_KEY;
  resetEnv();

  const config: RetryConfig = {
    strategy: "backoff",
    backoff: {
      initialInterval: 1,
      maxInterval: 3,
      exponent: 2,
      maxElapsedTime: 2000,
    },
  };
  let attempt = 0;
  const response = await retry(
    async () => (++attempt === 1 ? new Response("", { status: 503 }) : Response.json({ id: 1 })),
    { config, statusCodes: ["503"] },
  );
  assert.equal(attempt, 2);
  assert(matchResponse(response, "2XX", "application/json"));
  const [parsed] = await match(json(200, { parse: (v) => v }))(
    response,
    new Request("https://local.invalid"),
  );
  assert.deepEqual(parsed.value, { id: 1 });

  const calls: Request[] = [];
  const httpClient = new HTTPClient({
    fetcher: async (input, init) => {
      calls.push(new Request(input, init));
      return Response.json({ message: "missing" }, { status: 418 });
    },
  });
  const sdk = new Orq({
    serverURL: "https://local.invalid/base/",
    apiKey: async () => "Bearer key",
    httpClient,
  });
  for (const keyOrID of [".", ".."]) {
    await assert.rejects(sdk.deployments.listVersions({ keyOrID }), InvalidRequestError);
  }
  assert.equal(calls.length, 0);
  await assert.rejects(
    sdk.deployments.listVersions({ keyOrID: "a+/b &?", startingAfter: "01ARZ3NDEKTSV4RRFFQ69G5FAV" }),
    APIError,
  );
  assert.equal(calls.length, 1);
  assert.equal(
    calls[0].url,
    "https://local.invalid/base/v2/deployments/a%2B%2Fb%20%26%3F/versions?limit=10&starting_after=01ARZ3NDEKTSV4RRFFQ69G5FAV",
  );
  assert.equal(calls[0].headers.get("Authorization"), "Bearer key");
}
void check();
