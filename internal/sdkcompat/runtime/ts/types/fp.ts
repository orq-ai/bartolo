export type Result<T, E = unknown> =
  { ok: true; value: T; error?: never } | { ok: false; value?: never; error: E };

export const OK = <T>(value: T): Result<T, never> => ({ ok: true, value });
export const ERR = <E>(error: E): Result<never, E> => ({ ok: false, error });
export function unwrap<T>(result: Result<T>): T {
  if (!result.ok) throw result.error;
  return result.value;
}
export async function unwrapAsync<T>(result: PromiseLike<Result<T>>): Promise<T> {
  return unwrap(await result);
}
