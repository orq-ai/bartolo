import { AdditionalClient } from "../additional/client.js";
import { SDK_METADATA } from "./config.js";
import { env } from "./env.js";
import type { ClientSDK } from "./sdks.js";

const clients = new WeakMap<ClientSDK, AdditionalClient>();

export function additional(client: ClientSDK): AdditionalClient {
  let value = clients.get(client);
  if (!value) {
    const { apiKey, httpClient, timeoutMs, userAgent } = client._options;
    value = new AdditionalClient({
      apiKey: apiKey ?? env().ORQ_API_KEY,
      serverURL: client._baseURL?.toString(),
      fetch: httpClient && ((input, init) => httpClient.request(new Request(input, init))),
      timeoutMs,
      userAgent: userAgent ?? SDK_METADATA.userAgent,
    });
    clients.set(client, value);
  }
  return value;
}
