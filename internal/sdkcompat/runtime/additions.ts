import { AdditionalClient } from "../additional/client.js";
import { SDK_METADATA } from "./config.js";
import { env } from "./env.js";
import type { ClientSDK } from "./sdks.js";

const clients = new WeakMap<ClientSDK, AdditionalClient>();

export function additional(client: ClientSDK): AdditionalClient {
  let value = clients.get(client);
  if (!value) {
    const { apiKey, timeoutMs, userAgent } = client._options;
    const token = apiKey ?? env().ORQ_API_KEY;
    value = new AdditionalClient({
      ...(token !== undefined ? { apiKey: token } : {}),
      ...(client._baseURL ? { serverURL: client._baseURL.toString() } : {}),
      ...(timeoutMs !== undefined ? { timeoutMs } : {}),
      async dispatch(operationID, request) {
        // The native runtime already owns the retry loop and deadline.
        const result = await client._do(request, {
          context: {
            operationID,
            baseURL: client._baseURL ?? new URL(request.url).origin,
            options: client._options,
            oAuth2Scopes: null,
            securitySource: apiKey,
            resolvedSecurity: null,
            retryConfig: { strategy: "none" },
          },
          isErrorStatusCode: status => status >= 400,
          retryConfig: { strategy: "none" },
          retryCodes: [],
        });
        if (!result.ok) throw result.error;
        return result.value;
      },
      userAgent: userAgent ?? SDK_METADATA.userAgent,
    });
    clients.set(client, value);
  }
  return value;
}
