import type { Security } from "../models/components/security.js";

export const SecurityErrorCode = {
  Incomplete: "incomplete",
  UnrecognisedSecurityType: "unrecognized_security_type",
} as const;
export type SecurityErrorCode = (typeof SecurityErrorCode)[keyof typeof SecurityErrorCode];
export class SecurityError extends Error {
  constructor(
    public code: SecurityErrorCode,
    message: string,
  ) {
    super(message);
    this.name = "SecurityError";
  }
  static incomplete() {
    return new SecurityError(SecurityErrorCode.Incomplete, "Incomplete security configuration");
  }
  static unrecognizedType(type: string) {
    return new SecurityError(
      SecurityErrorCode.UnrecognisedSecurityType,
      "Unsupported security scheme " + type,
    );
  }
}

type Basic = { username?: string; password?: string };
type ClientCredentials = { clientID?: string; clientSecret?: string };

export type SecurityState = {
  basic: Basic;
  headers: Record<string, string>;
  queryParams: Record<string, string>;
  cookies: Record<string, string>;
  oauth2: { type: "none" } | ({ type: "password"; tokenURL: string } & Required<Basic> & ClientCredentials);
};

type Input<T extends string, V> = { type: T; value: V | null | undefined };
export type SecurityInput =
  | Input<"http:basic", Basic>
  | (Input<
      "http:bearer" | "apiKey:header" | "apiKey:query" | "apiKey:cookie" | "openIdConnect" | "oauth2",
      string
    > & { fieldName: string })
  | (Input<"oauth2:client_credentials", string | ClientCredentials> & { fieldName?: string })
  | (Input<"oauth2:password", string> & { fieldName?: string })
  | (Input<"http:custom", unknown> & { fieldName?: string });

export function resolveSecurity(...options: SecurityInput[][]): SecurityState | null {
  for (const inputs of options) {
    if (inputs.some((input) => input.value == null)) continue;
    const state: SecurityState = {
      basic: {},
      headers: {},
      queryParams: {},
      cookies: {},
      oauth2: { type: "none" },
    };
    for (const item of inputs) {
      if (item.type === "http:basic") {
        state.basic = { ...item.value };
        continue;
      }
      if (item.type === "oauth2:client_credentials" && typeof item.value !== "string") continue;
      const name = item.fieldName ?? "Authorization";
      const token = String(item.value);
      switch (item.type) {
        case "apiKey:query":
          state.queryParams[name] = token;
          break;
        case "apiKey:cookie":
          state.cookies[name] = token;
          break;
        case "apiKey:header":
        case "http:custom":
          state.headers[name] = token;
          break;
        case "http:bearer":
        case "openIdConnect":
        case "oauth2":
        case "oauth2:client_credentials":
        case "oauth2:password":
          state.headers[name] = /^Bearer /i.test(token) ? token : "Bearer " + token;
          break;
        default:
          throw SecurityError.unrecognizedType((item as { type: string }).type);
      }
    }
    return state;
  }
  return null;
}

export function resolveGlobalSecurity(
  security: Partial<Security> | null | undefined,
  allowedFields = [0],
): SecurityState | null {
  if (allowedFields.some((i) => i !== 0)) throw new RangeError("Invalid security field");
  if (!allowedFields.length || !security?.apiKey) return null;
  return resolveSecurity([{ type: "http:bearer", value: security.apiKey, fieldName: "Authorization" }]);
}

export async function extractSecurity<T extends string | Record<string, unknown>>(
  source: T | (() => Promise<T>) | undefined,
): Promise<T | undefined> {
  return typeof source === "function" ? source() : source;
}
