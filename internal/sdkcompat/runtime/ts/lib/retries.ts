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
  config: RetryConfig,
  statuses: string[],
  signal: AbortSignal,
) {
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
      if (
        !statuses.some(
          (code) => String(response.status) === code || code === String(response.status)[0] + "XX",
        )
      )
        return response;
      const after = Number(response.headers.get("retry-after")) * 1000;
      if (Number.isFinite(after)) wait = Math.max(wait, after);
      if (Date.now() + wait >= end) return response;
      await response.body?.cancel();
    } catch (error) {
      if (!config.retryConnectionErrors || signal.aborted || Date.now() + wait >= end) throw error;
    }
    await delay(wait, signal);
    wait = Math.max(1, Math.min(wait * backoff.exponent, backoff.maxInterval));
  }
}
