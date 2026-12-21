// Compile this file unchanged against both installed packages.
import { strict as assert } from "node:assert";
import { Orq } from "@orq-ai/node";
import { OrqCore } from "@orq-ai/node/core.js";
import { agentsList } from "@orq-ai/node/funcs/agentsList.js";
import { Orq as LazyOrq } from "@orq-ai/node/sdk/sdk.lazy.js";
import {
  QueryParamType,
  type ListAgentsResponseBody,
  type SearchWebResponse,
} from "@orq-ai/node/models/operations/index.js";

async function check() {
  const manifest = require("@orq-ai/node/package.json");
  assert.equal(manifest.name, "@orq-ai/node");
  assert.equal(manifest.version, process.env.BARTOLO_COMPAT_NODE_VERSION);
  const options = { serverURL: process.argv[2], apiKey: "test-token" };
  const kind: QueryParamType = QueryParamType.Internal;
  const client = new Orq(options);
  const page: ListAgentsResponseBody = await client.agents.list(2, "cursor+7", undefined, kind);
  assert.deepEqual(page, { object: "list", data: [], hasMore: false });
  assert.deepEqual(await new LazyOrq(options).agents.list(2, "cursor+7", undefined, kind), page);
  const [result, call] = await agentsList(new OrqCore(options), 2, "cursor+7", undefined, kind).$inspect();
  assert.equal(call.status, "complete");
  assert(result.ok);
  assert.deepEqual(result.value, page);

  const search: SearchWebResponse = await client.websearch.search({
    provider: "exa",
    query: "test",
    limit: 1,
  });
  assert.equal(search.result.metadata.requestId, "r1");
  assert.equal(search.headers["x-orq-trace-id"]?.[0], "trace-local");
}

void check();
