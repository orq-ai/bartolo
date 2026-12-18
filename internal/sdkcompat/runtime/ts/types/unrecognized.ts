declare const brand: unique symbol;
export type Unrecognized<T> = T & { [brand]: "unrecognized" };
let total = 0;

export function unrecognized<T>(value: T): Unrecognized<T> {
  total++;
  return value as Unrecognized<T>;
}

export function startCountingUnrecognized() {
  const start = total;
  return {
    end(delta?: number) {
      const count = total - start;
      if (delta !== undefined) total = start + delta;
      return count;
    },
  };
}
