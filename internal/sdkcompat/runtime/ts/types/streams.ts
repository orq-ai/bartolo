export function isReadableStream<T = Uint8Array>(val: unknown): val is ReadableStream<T> {
  return typeof (val as ReadableStream<T> | null)?.getReader === "function";
}
