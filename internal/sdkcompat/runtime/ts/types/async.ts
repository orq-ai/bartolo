export type APICall =
  | { status: "complete"; request: Request; response: Response }
  | { status: "request-error"; request: Request; response?: undefined }
  | { status: "invalid"; request?: undefined; response?: undefined };

export class APIPromise<T> implements Promise<T> {
  readonly [Symbol.toStringTag] = "APIPromise";
  private readonly call: Promise<[T, APICall]>;
  constructor(value: [T, APICall] | Promise<[T, APICall]>) {
    this.call = Promise.resolve(value);
  }
  $inspect(): Promise<[T, APICall]> {
    return this.call;
  }
  then<A = T, B = never>(
    ok?: ((value: T) => A | PromiseLike<A>) | null,
    error?: ((reason: any) => B | PromiseLike<B>) | null,
  ): Promise<A | B> {
    return this.call.then(([value]) => value).then(ok, error);
  }
  catch<A = never>(error?: ((reason: any) => A | PromiseLike<A>) | null): Promise<T | A> {
    return this.then(undefined, error);
  }
  finally(fn?: (() => void) | null): Promise<T> {
    return this.then().finally(fn);
  }
}
