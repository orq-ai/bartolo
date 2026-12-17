import { type Result, unwrap } from "./fp.js";

type Page<V> = V & { next: Paginator<V> };
export type Paginator<V> = () => Promise<Page<V>> | null;
export type PageIterator<V, State = unknown> = Page<V> & {
  [Symbol.asyncIterator](): AsyncIterableIterator<V>;
  "~next"?: State | undefined;
};

export function createPageIterator<V>(page: Page<V>, halt: (value: V) => boolean) {
  return {
    async *[Symbol.asyncIterator](): AsyncIterableIterator<V> {
      let current: Page<V> | null = page;
      while (current) {
        yield await (current as V);
        if (halt(current)) break;
        current = await current.next();
      }
    },
  };
}

export function haltIterator<V extends object>(value: V): PageIterator<V, undefined> {
  return {
    ...value,
    next: () => null,
    async *[Symbol.asyncIterator]() {
      yield value;
    },
  };
}

export async function unwrapResultIterator<V, State>(
  promise: Promise<PageIterator<Result<V>, State>>,
): Promise<PageIterator<V, State>> {
  function convert(item: Page<Result<V>>): Page<V> {
    return Object.assign({}, unwrap(item), {
      next() {
        const following = item.next();
        return following && following.then(convert);
      },
    });
  }
  const first = await promise;
  const page = convert(first);
  return Object.assign(
    page,
    createPageIterator(page, () => false),
    { "~next": first["~next"] },
  );
}
export const URL_OVERRIDE = Symbol("url override");
