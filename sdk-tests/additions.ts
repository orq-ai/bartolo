// Check new operations attached to published groups and new subtrees.
import { HTTPClient, Orq } from "./typescript/dist/index.js";
import type { AgentsStatusResponse } from "./typescript/dist/additional/models.js";

async function check() {
  const paths: string[] = [];
  const httpClient = new HTTPClient({
    async fetcher(input, init) {
      const request = new Request(input, init);
      const url = new URL(request.url);
      if (
        request.headers.get("authorization") !== "Bearer test" ||
        url.host !== "test.invalid" ||
        url.searchParams.get("filter_string") !== "a+b"
      ) {
        throw new Error("Missing credentials, server or parameter");
      }
      if (request.headers.get("accept") === "text/event-stream") {
        if (url.pathname !== "/v2/agents/status") throw new Error("Wrong SSE route");
        return new Response(
          'id: 42\nevent: ready\nretry: 500\ndata: {"is_ready":true}\n\ndata: [DONE]\n\ndata: {}\n\n',
        );
      }
      paths.push(url.pathname);
      return Response.json({ is_ready: true });
    },
  });
  const sdk = new Orq({ serverURL: "https://test.invalid", apiKey: async () => "test", httpClient });
  const req = { filterString: "a+b" };
  const first: AgentsStatusResponse = await sdk.agents.status(req);
  const events = [];
  for await (const event of await sdk.agents.statusStream(req)) events.push(event);
  if (
    events.length !== 1 ||
    !events[0].data.isReady ||
    events[0].id !== "42" ||
    events[0].event !== "ready" ||
    events[0].retry !== 500
  )
    throw new Error("Invalid SSE envelope");
  if (
    !first.isReady ||
    !(await sdk.agents.responses.status(req)).isReady ||
    !(await sdk.agents.revisions.get(req)).isReady ||
    !(await sdk.history.get(req)).isReady ||
    typeof sdk.agents.list !== "function" ||
    paths.join(",") !==
      "/v2/agents/status,/v2/agents.responses/status,/v2/agents.revisions/get,/v2/history/get"
  ) {
    throw new Error("Unexpected service layout or result");
  }
}

void check();
