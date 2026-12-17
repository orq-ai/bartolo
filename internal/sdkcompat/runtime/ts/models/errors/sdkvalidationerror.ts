import type * as z from "zod/v3";
export class SDKValidationError extends Error {
  readonly rawValue: unknown;
  readonly rawMessage: unknown;
  static override [Symbol.hasInstance](instance: unknown): instance is SDKValidationError {
    return instance instanceof Error && instance.name === "SDKValidationError";
  }
  constructor(message: string, cause: unknown, rawValue: unknown) {
    super(message, { cause });
    this.name = "SDKValidationError";
    this.rawMessage = message;
    this.rawValue = rawValue;
  }
  pretty(): string {
    return this.cause instanceof Error ? this.message + "\n" + this.cause.message : this.message;
  }
}
export function formatZodError(err: z.ZodError, level = 0): string {
  return err.issues.map((i) => "  ".repeat(level) + i.path.join(".") + ": " + i.message).join("\n");
}
