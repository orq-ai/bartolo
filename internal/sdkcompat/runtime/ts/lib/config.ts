import type { Logger } from "./logger.js";
import type { HTTPClient } from "./http.js";
import type { RetryConfig } from "./retries.js";

export type SDKOptions = {
  apiKey?: string | (() => Promise<string>) | undefined;
  httpClient?: HTTPClient;
  serverIdx?: number | undefined;
  serverURL?: string | undefined;
  userAgent?: string | undefined;
  retryConfig?: RetryConfig;
  timeoutMs?: number;
  debugLogger?: Logger;
};
export function serverURLFromOptions(options: SDKOptions): URL | null {
  const url = options.serverURL || ServerList[options.serverIdx ?? 0];
  if (url === undefined) throw new RangeError("Invalid server index");
  return url ? new URL(url) : null;
}
