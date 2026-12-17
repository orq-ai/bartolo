export class HTTPClientError extends Error {
  readonly cause: unknown;
  name: string = "HTTPClientError";
  constructor(message: string, opts?: { cause?: unknown }) {
    super(message, opts);
    this.cause = opts?.cause;
  }
}
export class UnexpectedClientError extends HTTPClientError {
  name = "UnexpectedClientError";
}
export class InvalidRequestError extends HTTPClientError {
  name = "InvalidRequestError";
}
export class RequestAbortedError extends HTTPClientError {
  readonly name = "RequestAbortedError";
}
export class RequestTimeoutError extends HTTPClientError {
  readonly name = "RequestTimeoutError";
}
export class ConnectionError extends HTTPClientError {
  readonly name = "ConnectionError";
}
