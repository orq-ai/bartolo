import { ClientNameXXError } from "./clientnamexxerror.js";

export class ResponseValidationError extends ClientNameXXError {
  readonly rawValue: unknown;
  readonly rawMessage: unknown;
  constructor(
    message: string,
    extra: {
      response: Response;
      request: Request;
      body: string;
      cause: unknown;
      rawValue: unknown;
      rawMessage: unknown;
    },
  ) {
    super(message, extra);
    this.cause = extra.cause;
    this.rawValue = extra.rawValue;
    this.rawMessage = extra.rawMessage;
  }
  pretty(): string {
    return this.cause instanceof Error ? this.message + "\n" + this.cause.message : this.message;
  }
}
