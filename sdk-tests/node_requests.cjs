// Exercise every method using the same synthetic inputs and mock transport.
// Every success is decoded by the released package as well as the candidate.
// Python consumes the very same JSON responses in python_requests.py.
const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const { pathToFileURL } = require("node:url");
const [contract, original, candidate] = process.argv.slice(2);
const fixture = require(process.env.BARTOLO_COMPAT_RELEASE);
const { services: groups, models } = JSON.parse(fs.readFileSync(contract, "utf8"));
const ops = require(path.join(original, "models/operations/index.js"));
const components = require(path.join(original, "models/components/index.js"));
const errors = require(path.join(original, "models/errors/index.js"));

// Check the public runtime surface too, including enum values, serializers,
// schemas, entry points and the separately shipped ESM integration.
function compareExports(expected, actual, module) {
  for (const [name, value] of Object.entries(expected)) {
    assert.ok(Object.hasOwn(actual, name), module + " lacks " + name);
    assert.equal(typeof actual[name], typeof value, module + " · " + name);
    if (
      value &&
      typeof value === "object" &&
      Object.getPrototypeOf(value) === Object.prototype &&
      Object.values(value).every((item) => ["number", "boolean", "string"].includes(typeof item))
    ) {
      assert.deepEqual(actual[name], value, module + " · " + name);
    }
  }
  return Object.keys(expected).length;
}

async function checkModules() {
  let count = 0;
  for (const ns of ["components", "operations", "errors"]) {
    const file = "models/" + ns + "/index.js";
    count += compareExports(require(path.join(original, file)), require(path.join(candidate, file)), file);
  }
  assert.equal(count, fixture.model_exports);
  for (const file of ["index.js", "node.js", "core.js"]) {
    compareExports(require(path.join(original, file)), require(path.join(candidate, file)), file);
  }
  let helpers = 0;
  for (const dir of ["types", "hooks", "lib"]) {
    for (const file of fs.readdirSync(path.join(original, dir)).filter((name) => name.endsWith(".js"))) {
      helpers += compareExports(
        require(path.join(original, dir, file)),
        require(path.join(candidate, dir, file)),
        dir + "/" + file,
      );
    }
  }
  if (fixture.registry) assert.ok(helpers > 0);
  else assert.equal(helpers, 116);
  const langchain = (dir) => import(pathToFileURL(path.join(dir, "langchain/index.mjs")).href);
  compareExports(await langchain(original), await import("@orq-ai/node/langchain"), "langchain");
  console.log(
    "Node · " +
      count +
      " model and " +
      helpers +
      " helper exports, entry points and LangChain exports matched",
  );
}

function sample(schema, depth = 0) {
  if (!schema) return;
  if (depth > 15) return undefined;
  const def = schema._def,
    next = (s) => sample(s, depth + 1);
  switch (def.typeName) {
    case "ZodEffects":
      return next(def.schema);
    case "ZodPipeline":
      return next(def.in);
    case "ZodLazy":
      return next(def.getter());
    case "ZodNullable":
      return null;
    case "ZodOptional":
      return undefined;
    case "ZodDefault":
      return next(def.innerType);
    case "ZodUnion":
    case "ZodDiscriminatedUnion": {
      for (const option of def.options) {
        const value = next(option);
        if (option.safeParse(value).success) return value;
      }
      return next(def.options[0]);
    }
    case "ZodObject":
      return Object.fromEntries(
        Object.entries(def.shape())
          .map(([k, v]) => [k, next(v)])
          .filter(([, v]) => v !== undefined),
      );
    case "ZodRecord":
      return {};
    case "ZodLiteral":
      return def.value;
    case "ZodEnum":
      return def.values[0];
    case "ZodNativeEnum":
      return Object.values(def.values)[0];
    case "ZodString":
      return def.checks.some((c) => c.kind === "datetime") ? "2025-01-01T00:00:00Z" : "sample";
    case "ZodNumber":
      return 1;
    case "ZodBoolean":
      return true;
    case "ZodDate":
      return new Date("2025-01-01");
    case "ZodTuple":
      return def.items.map(next);
    case "ZodArray":
      return [];
    case "ZodSet":
      return new Set();
    case "ZodAny":
    case "ZodUnknown":
      return "example";
    case "ZodNull":
      return null;
    case "ZodIntersection":
      return { ...next(def.left), ...next(def.right) };
    default:
      throw Error(def.typeName);
  }
}
// The request examples exercise only a fraction of the generated types. Probe
// every released validator separately, including optional and nested fields.
// Test the decoded value as well as acceptance. Error text is not an API.
function checkValidators() {
  const codecs = new Map();
  for (const model of models) {
    const name = model.area + "." + model.name;
    if (model.to) codecs.set(name + "$outboundSchema", model.to);
    if (model.from) codecs.set(name + "$inboundSchema", model.from);
  }
  let helpers = 0,
    schemas = 0,
    checks = 0;
  for (const ns of ["components", "operations", "errors"]) {
    const file = "models/" + ns + "/index.js";
    const source = require(path.join(original, file));
    const generated = require(path.join(candidate, file));
    const remaining = new Set(
      Object.keys(source).filter((key) => key.endsWith("JSON") && typeof source[key] === "function"),
    );
    for (const [name, expected] of Object.entries(source)) {
      if (!name.endsWith("boundSchema")) continue;
      schemas++;
      const actual = generated[name];
      const key = ns + "." + name;
      const normalize = (value) => {
        if (value instanceof Error) return [value.constructor.name, value.data$];
        if (value instanceof ReadableStream) return "stream";
        return value;
      };
      function check(input, scenario) {
        const a = expected.safeParse(input);
        const b = actual.safeParse(input);
        const label = key + " · " + scenario;
        assert.equal(b.success, a.success, label);
        if (a.success) assert.deepEqual(normalize(b.data), normalize(a.data), label);
        checks++;
        return a.success;
      }
      let input = sample(expected);
      if (ns === "errors" && input && typeof input === "object" && "request$" in input) {
        input.request$ = new Request("https://test.invalid");
        input.response$ = new Response("");
        input.body$ = "";
      }
      if (input?.fileName && input.content === "example") input.content = new Uint8Array([0, 1, 2]);
      if (name === "ExperimentRunExportResponse$inboundSchema") input = new ReadableStream();
      if (
        ns === "operations" &&
        ["StreamAgentResponseBody$inboundSchema", "StreamRunAgentResponseBody$inboundSchema"].includes(name)
      ) {
        const data = sample(components.AgentExecutionStartedStreamingEvent$inboundSchema);
        input = { data };
        assert.ok(check({ data: JSON.stringify(data) }, "SSE frame"), key);
      }
      assert.ok(check(input, "valid sample"), key);
      const helper = codecs.get(key);
      if (helper) {
        remaining.delete(helper);
        if (helper.endsWith("ToJSON")) {
          assert.deepEqual(JSON.parse(generated[helper](input)), JSON.parse(source[helper](input)), helper);
        } else {
          for (const json of [JSON.stringify(input), "{", "null"]) {
            const a = source[helper](json);
            const b = generated[helper](json);
            assert.equal(b.ok, a.ok, helper);
            if (a.ok) assert.deepEqual(normalize(b.value), normalize(a.value), helper);
            else assert.equal(b.error.constructor.name, a.error.constructor.name, helper);
          }
        }
        helpers++;
      }
      for (const trial of [null, {}, 1.3, "bad_value", []]) check(trial, "alternate input");
      if (!input || typeof input !== "object" || input instanceof ReadableStream) continue;
      check({ ...input, future: "new" }, "extra field");
      let root = expected;
      while (root._def.schema || root._def.getter || root._def.in)
        root = root._def.schema ?? root._def.in ?? root._def.getter();
      if (root._def.typeName !== "ZodObject") continue;
      for (const [field, schema] of Object.entries(root.shape)) {
        const minimal = { ...input };
        delete minimal[field];
        check(minimal, "missing " + field);
        let inner = schema;
        while (inner._def.innerType) inner = inner._def.innerType;
        for (const trial of [
          null,
          false,
          1,
          1.3,
          "string",
          "2020-01-02T03:04:05.000Z",
          ["x"],
          {},
          sample(inner),
        ]) {
          check({ ...input, [field]: trial }, "field " + field);
        }
      }
    }
    assert.deepEqual([...remaining], [], "unexercised JSON helpers in " + ns);
  }
  console.log("Node · " + helpers + " JSON helpers matched");
  if (fixture.registry) {
    // Enumerate the actual published validators, independent of the lock.
    const expected = [components, ops, errors].flatMap(Object.keys).filter((k) => k.endsWith("boundSchema"));
    assert.equal(schemas, expected.length);
    assert.ok(schemas > 0 && checks >= 6 * schemas);
  } else {
    assert.equal(schemas, fixture.validators);
    assert.equal(checks, fixture.validator_checks);
  }
  console.log("Node · " + schemas + " validators matched across " + checks + " cases");
}

function signature(m) {
  const file = path.join(original, "funcs", m.ts.module + ".d.ts");
  return fs.readFileSync(file, "utf8").replace(/\s+/g, "");
}
function args(m) {
  if (m.id === "ListAgents") return [2, "cursor+7", undefined, "internal"];
  if (m.route === "/v3/websearch") return [{ provider: "exa", query: "test", limit: 1 }];
  if (!m.ts.request) return [];
  if (signature(m).includes("request:Array<")) return [[]];
  const [ns, symbol] = m.ts.request.split(".");
  let schema = (ns === "operations" ? ops : components)[symbol + "$outboundSchema"];
  const value = sample(schema);
  // Fill optional path and query values too. Try reserved characters and
  // a valid cursor before falling back to the required-input sample.
  if (m.verb === "GET") {
    while (schema._def.schema) schema = schema._def.schema;
    for (const [name, field] of Object.entries(schema.shape ?? {})) {
      let type = field;
      while (type._def.innerType) type = type._def.innerType;
      const base = sample(type);
      let candidates = [base];
      if (base === "sample") candidates.unshift("a+/b &?x=y", "01ARZ3NDEKTSV4RRFFQ69G5FAV");
      if (type._def.typeName === "ZodArray")
        candidates.unshift([sample(type._def.type), sample(type._def.type)]);
      const item = candidates.find((candidate) => field.safeParse(candidate).success);
      if (item !== undefined) value[name] = item;
    }
  }
  if (
    ["createImageEdit", "createImageVariation", "createTranscription", "createTranslation"].includes(m.id)
  ) {
    const audio = m.route.includes("/audio/");
    value[audio ? "file" : "image"] = {
      fileName: audio ? "sample.mp3" : "sample.png",
      content: new Uint8Array([0, 7, 42, 255]),
    };
    // Both are arrays. The released SDK uses a comma-separated form field
    // for the codes and a JSON part for the list of fallback objects.
    value.fallbackOnCodes = [429, 503];
    value.fallbacks = [{ model: "alternate" }];
    if (m.id === "createTranscription") value.timestampGranularities = ["word", "segment"];
  }
  return m.arguments[0] === "request" ? [value] : m.arguments.map((k) => value[k]);
}
function errorResponses(m) {
  const replies = [];
  for (const result of m.ts.results.filter((r) => r.status[0] !== "2")) {
    const symbol = result.model.split(".")[1];
    const payload = sample(errors[symbol + "$inboundSchema"]);
    for (const key of ["request$", "response$", "body$"]) delete payload[key];
    replies.push({ status: Number(result.status), media: result.media, body: JSON.stringify(payload) });
  }
  return replies;
}
function successfulResponse(m, result) {
  const status = Number(result.status);
  const media = result.media;
  if (!media) return { status, media: "application/json", body: null };
  if (media === "text/event-stream") {
    const schema = {
      deploymentsStream: ops.Data$inboundSchema,
      agentsStream: components.AgentExecutionStartedStreamingEvent$inboundSchema,
      agentsStreamRun: components.AgentExecutionStartedStreamingEvent$inboundSchema,
      agentsResponsesCreate: components.ResponseStreamingEvent$inboundSchema,
      responsesCreate: components.ResponseStreamEvent$inboundSchema,
      routerChatCompletionsCreate: ops.CreateChatCompletionData$inboundSchema,
      routerCompletionsCreate: ops.CreateCompletionData$inboundSchema,
    }[m.ts.module];
    assert.ok(schema, m.ts.module);
    const payload = sample(schema);
    return {
      status,
      media: "text/event-stream",
      body: "data: " + JSON.stringify(payload) + "\n\ndata: [DONE]\n\ndata: {}\n\n",
    };
  }
  if (m.ts.module === "experimentsExportRun") {
    return { status, media, body: media === "text/csv" ? "a,b\n1,2\n" : '{"example":true}\n' };
  }
  if (media === "application/jsonl") return { status, media, body: '{"example":true}\n' };
  assert.equal(media, "application/json");
  if (signature(m).includes("APIPromise<Result<Array<")) return { status, media, body: "[]" };
  const [ns, symbol] = result.model.split(".");
  const schema = (ns === "operations" ? ops : components)[symbol + "$inboundSchema"];
  assert.ok(schema, m.ts.module);
  const payload = sample(schema);
  // Pydantic requires these free-form fields. Zod accepts them as missing.
  if (m.route === "/v3/router/responses" || m.route === "/v3/router/responses/{response_id}") {
    payload.text = { format: { type: "text" } };
    payload.tool_choice = "auto";
  }
  return {
    status,
    media: "application/json",
    body: JSON.stringify(payload?.Result ?? payload),
  };
}
async function normalize(result, media) {
  if (media === "text/event-stream") {
    const events = [];
    for await (const event of result) events.push(event);
    assert.equal(events.length, 1, "one event before [DONE]");
    return JSON.parse(JSON.stringify(events));
  }
  if (result instanceof ReadableStream) return new Response(result).text();
  return result === undefined ? null : JSON.parse(JSON.stringify(result));
}

function client(dir) {
  const sdk = require(path.join(dir, "index.js"));
  let call, reply;
  const httpClient = new sdk.HTTPClient({
    fetcher: async (input, init) => {
      const req = new Request(input, init);
      const url = new URL(req.url);
      const type = req.headers.get("content-type")?.split(";")[0];
      let body;
      if (type === "multipart/form-data") {
        body = [];
        for (const [k, v] of await req.formData()) {
          body.push([
            k,
            typeof v === "string" ? v : [v.name, v.type, [...new Uint8Array(await v.arrayBuffer())]],
          ]);
        }
        body.sort();
      } else {
        body = await req.text();
        if (body && type === "application/json") body = JSON.parse(body);
      }
      call = {
        method: req.method,
        route: url.pathname,
        query: [...url.searchParams].sort(),
        auth: req.headers.get("authorization") === "Bearer fake",
        headers: [...req.headers].filter(([key]) => key !== "content-type"),
        userAgent: req.headers.get("user-agent"),
        accept: req.headers.get("accept"),
        type,
        body,
      };
      return new Response(reply.body, {
        status: reply.status,
        headers: { "content-type": reply.media, "x-orq-test": "local" },
      });
    },
  });
  const sdkClient = new sdk.Orq({ apiKey: "fake", serverURL: "https://local.invalid", httpClient });
  return async (group, method, values, response) => {
    call = undefined;
    reply = response;
    const service = group.reduce((v, k) => v[k], sdkClient);
    try {
      const result = await service[method](...values);
      assert.ok(call && response.status < 300, "expected successful call");
      return { ...call, output: await normalize(result, response.media) };
    } catch (e) {
      if (!call || response.status < 300 || e instanceof assert.AssertionError) throw e;
      assert.equal(e.statusCode, response.status, method + " · " + e);
      if (response.status !== 418) assert.ok(e.data$, method + " · expected a typed error");
      return { ...call, error: e.constructor.name, message: e.message, bodyText: e.body, data: e.data$ };
    }
  };
}
async function run() {
  await checkModules();
  checkValidators();
  const ref = client(original),
    gen = client(candidate);
  let count = 0,
    typed = 0;
  const replies = {};
  for (const s of groups)
    for (const m of s.methods) {
      const name = [...s.group, m.name].join(".");
      const data = args(m);
      const errors = errorResponses(m);
      typed += errors.length;
      const successes = m.ts.results
        .filter((x) => x.status[0] === "2")
        .map((x, i) => ({
          ...successfulResponse(m, x),
          override: i > 0 && !!m.ts.override,
        }));
      assert.ok(successes.length, name);
      const cases = [
        ...successes,
        { status: 418, media: "application/json", body: '{"message":"sample"}' },
        ...errors,
      ];
      replies[m.verb + " " + m.route] = cases;
      for (const response of cases) {
        const inputs = response.override ? [...data, { acceptHeaderOverride: response.media }] : data;
        const a = await ref(s.group, m.name, inputs, response);
        const b = await gen(s.group, m.name, inputs, response);
        if (response.override) assert.equal(a.accept, response.media, name);
        assert.equal(a.method, m.verb, name);
        assert.equal(a.auth, true, name);
        assert.deepEqual(b, a, name);
      }
      count++;
    }
  assert.equal(count, fixture.methods);
  assert.equal(typed, fixture.typed_errors);
  assert.equal(Object.values(replies).flat().length, fixture.wire);
  assert.equal(Object.keys(replies).length, count);
  console.log(
    "TypeScript · " + count + " methods matched for success and HTTP 418, plus " + typed + " typed errors",
  );
  fs.writeFileSync("responses.json", JSON.stringify(replies, null, 2));
}
run();
