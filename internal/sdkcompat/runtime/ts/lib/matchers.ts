import { APIError } from "../models/errors/apierror.js";
import { ResponseValidationError } from "../models/errors/responsevalidationerror.js";
import { ERR, OK, type Result } from "../types/fp.js";
import { matchContentType, matchStatusCode, type StatusCodePredicate } from "./http.js";

export type Encoding = "jsonl" | "json" | "text" | "bytes" | "stream" | "sse" | "nil" | "fail";
type MatchOptions = { ctype?: string; hdrs?: boolean; key?: string; sseSentinel?: string };
type Parser<T> = { parse(raw: unknown): T };
export type ValueMatcher<T> = MatchOptions & {
  enc: Encoding;
  codes: StatusCodePredicate;
  schema: Parser<T>;
};
export type ErrorMatcher<E> = ValueMatcher<E> & { err: true };
export type FailMatcher = { enc: "fail"; codes: StatusCodePredicate };
export type Matcher<T, E> = ValueMatcher<T> | ErrorMatcher<E> | FailMatcher;
export type MatchedValue<M> = M extends Matcher<infer T, any>[] ? T : never;
export type MatchedError<M> = M extends Matcher<any, infer E>[] ? E : never;
export type MatchFunc<T, E> = (
  response: Response,
  request: Request,
  options?: { resultKey?: string; extraFields?: Record<string, unknown> },
) => Promise<[Result<T, E>, unknown]>;

function decoders(enc: Encoding) {
  function value<T>(codes: StatusCodePredicate, schema: Parser<T>, opts?: MatchOptions): ValueMatcher<T> {
    return { enc, codes, schema, ...opts };
  }
  function error<E>(codes: StatusCodePredicate, schema: Parser<E>, opts?: MatchOptions): ErrorMatcher<E> {
    return { ...value(codes, schema, opts), err: true };
  }
  return [value, error] as const;
}

export const [json, jsonErr] = decoders("json");
export const [jsonl, jsonlErr] = decoders("jsonl");
export const [text, textErr] = decoders("text");
export const [stream, streamErr] = decoders("stream");
export const [sse, sseErr] = decoders("sse");
export const [bytes, bytesErr] = decoders("bytes");
export const [nil, nilErr] = decoders("nil");

export function fail(codes: StatusCodePredicate): FailMatcher {
  return { enc: "fail", codes };
}

export function unpackHeaders(headers: Headers): Record<string, string[]> {
  return Object.fromEntries([...headers].map(([key, val]) => [key, [val]]));
}

const media: Record<Encoding, string> = {
  json: "application/json",
  jsonl: "application/jsonl",
  text: "text/plain",
  stream: "application/octet-stream",
  bytes: "application/octet-stream",
  sse: "text/event-stream",
  nil: "*/*",
  fail: "*/*",
};

export function match<T, E>(
  ...matchers: Matcher<T, E>[]
): MatchFunc<T, E | APIError | ResponseValidationError> {
  return async (response, request, options) => {
    const rule = matchers.find(
      (item) =>
        matchStatusCode(response, item.codes) &&
        (item.enc === "fail" || matchContentType(response, item.ctype ?? media[item.enc])),
    );
    const meta = { response, request, body: "" };
    let raw: unknown;
    try {
      if (!rule || !("schema" in rule)) {
        meta.body = await response.text();
        const kind = rule ? "API error occurred" : "Unexpected Status or Content-Type";
        const message = kind + ": Status " + response.status + ". Body: " + meta.body;
        return [ERR(new APIError(message, meta)), rule ? meta.body : undefined];
      }
      switch (rule.enc) {
        case "nil":
          break;
        case "stream":
        case "sse":
          raw = response.body;
          break;
        case "bytes":
          raw = new Uint8Array(await response.arrayBuffer());
          break;
        default:
          meta.body = await response.text();
          raw = rule.enc === "json" ? JSON.parse(meta.body) : meta.body;
      }
      const key = rule.key ?? ("err" in rule ? undefined : options?.resultKey);
      let input = key && raw !== undefined ? { [key]: raw } : raw;
      if (rule.hdrs || options?.extraFields) {
        input = {
          ...options?.extraFields,
          ...(rule.hdrs ? { Headers: unpackHeaders(response.headers) } : {}),
          ...(input as object),
        };
      }
      if ("err" in rule) {
        const error = rule.schema.parse({
          ...(input as object),
          request$: request,
          response$: response,
          body$: meta.body,
        });
        return [ERR(error), raw];
      }
      return [OK(rule.schema.parse(input)), raw];
    } catch (cause) {
      return [
        ERR(
          new ResponseValidationError("Response validation failed", {
            ...meta,
            cause,
            rawMessage: String(cause),
            rawValue: raw ?? meta.body,
          }),
        ),
        raw,
      ];
    }
  };
}
