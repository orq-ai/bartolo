import { isConnectionError, matchStatusCode } from "./http.js";

export class PermanentError extends Error {
  override readonly cause: unknown;
  constructor(message: string, options?: { cause?: unknown }) {
    super(message, options);
    this.cause = options?.cause;
  }
}
export class TemporaryError extends Error {
  constructor(
    message: string,
    public response: Response,
  ) {
    super(message);
  }
}

export type BackoffStrategy = {
  initialInterval: number;
  maxInterval: number;
  exponent: number;
  maxElapsedTime: number;
};
export type RetryConfig =
  | { strategy: "none" }
  | { strategy: "backoff"; backoff?: BackoffStrategy; retryConnectionErrors?: boolean };

function delay(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    signal.throwIfAborted();
    const abort = () => {
      clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, ms);
    signal.addEventListener("abort", abort, { once: true });
  });
}

export async function retry(
  send: () => Promise<Response>,
  options: { config: RetryConfig; statusCodes: string[] },
  signal: AbortSignal = new AbortController().signal,
): Promise<Response> {
  const { config, statusCodes } = options;
  if (config.strategy === "none") return send();
  const backoff = config.backoff ?? {
    initialInterval: 500,
    maxInterval: 60000,
    exponent: 1.5,
    maxElapsedTime: 3600000,
  };
  const end = Date.now() + backoff.maxElapsedTime;
  let wait = Math.max(1, backoff.initialInterval);
  for (;;) {
    signal.throwIfAborted();
    try {
      const response = await send();
      if (!matchStatusCode(response, statusCodes)) return response;
      const header = response.headers.get("retry-after");
      if (header) {
        const after = /^\d+$/.test(header) ? Number(header) * 1000 : Date.parse(header) - Date.now();
        if (after > 60_000) return response;
        if (Number.isFinite(after)) wait = Math.max(wait, after);
      }
      if (Date.now() + wait >= end) return response;
      await response.body?.cancel();
    } catch (error) {
      if (
        !config.retryConnectionErrors ||
        !isConnectionError(error) ||
        signal.aborted ||
        Date.now() + wait >= end
      )
        throw error;
    }
    await delay(wait, signal);
    wait = Math.max(1, Math.min(wait * backoff.exponent, backoff.maxInterval));
  }
}
