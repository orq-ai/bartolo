export class HTTPClientError extends Error {
  override readonly cause: unknown;
  override name: string = "HTTPClientError";
  constructor(message: string, opts?: { cause?: unknown }) {
    super(message, opts);
    this.cause = opts?.cause;
  }
}
export class UnexpectedClientError extends HTTPClientError {
  override name = "UnexpectedClientError";
}
export class InvalidRequestError extends HTTPClientError {
  override name = "InvalidRequestError";
}
export class RequestAbortedError extends HTTPClientError {
  override readonly name = "RequestAbortedError";
}
export class RequestTimeoutError extends HTTPClientError {
  override readonly name = "RequestTimeoutError";
}
export class ConnectionError extends HTTPClientError {
  override readonly name = "ConnectionError";
}
