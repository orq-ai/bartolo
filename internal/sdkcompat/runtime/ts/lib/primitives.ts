export function invariant(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

export type ExactPartial<T> = { [K in keyof T]?: T[K] | undefined };
type Labels<T> = { [K in keyof T]?: string | null };
export type Remap<T, M extends Labels<T>> = {
  [K in keyof T as M[K] extends string ? M[K] : M[K] extends null ? never : K]: T[K];
};

export function remap<T extends Record<string, unknown>, const M extends Labels<T>>(
  input: T,
  labels: M,
): Remap<T, M> {
  const entries = Object.entries(input).flatMap(([key, value]) => {
    const label = Object.hasOwn(labels, key) ? labels[key] : key;
    return label === null ? [] : [[label ?? key, value]];
  });
  return Object.fromEntries(entries) as Remap<T, M>;
}

export function combineSignals(...items: (AbortSignal | undefined | null)[]): AbortSignal | null {
  const signals = items.filter((s): s is AbortSignal => s != null);
  return signals.length === 0 ? null : signals.length === 1 ? signals[0]! : abortSignalAny(signals);
}

export function abortSignalAny(signals: AbortSignal[]): AbortSignal {
  if (typeof AbortSignal.any === "function") return AbortSignal.any(signals);
  const controller = new AbortController();
  for (const signal of signals) {
    if (signal.aborted) {
      controller.abort(signal.reason);
      break;
    }
    signal.addEventListener("abort", () => controller.abort(signal.reason), {
      once: true,
      signal: controller.signal,
    });
  }
  return controller.signal;
}

export function compactMap<T>(values: Record<string, T | undefined>): Record<string, T> {
  return Object.fromEntries(
    Object.entries(values).filter((entry): entry is [string, T] => entry[1] !== undefined),
  );
}

export function allRequired<V extends Record<string, unknown>>(v: V) {
  const values = Object.values(v);
  return values.length && values.every((value) => value != null)
    ? (v as { [K in keyof V]: NonNullable<V[K]> })
    : undefined;
}

export function isPlainObject(input: unknown): input is Record<string, unknown> {
  if (!input || typeof input !== "object") return false;
  const proto = Object.getPrototypeOf(input);
  return proto === null || proto === Object.prototype;
}

export function withinMaxLength(maxLength: number) {
  return (value: string) => Array.from(value).length <= maxLength;
}

export function matchesPattern(pattern: string, maxLength?: number) {
  const re = new RegExp(pattern);
  return (value: string) => (maxLength === undefined || value.length <= maxLength) && re.test(value);
}
