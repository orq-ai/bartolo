import { isPlainObject } from "./primitives.js";
import { isBlobLike } from "../types/blobs.js";

export class EncodingError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "EncodingError";
  }
}
export type CharEncoding = "percent" | "percentExceptReserved" | "none";
type Options = { explode?: boolean; charEncoding?: CharEncoding; allowEmptyValue?: string[] };
type Encoder = (key: string, value: unknown, options?: Options) => string | undefined;
type BulkQueryEncoder = (values: Record<string, unknown>, options?: Options) => string;

function format(value: unknown): string {
  return typeof value === "object" ? JSON.stringify(value) : String(value);
}

function encode(value: string, mode?: CharEncoding): string {
  if (mode === "percent") return encodeURIComponent(value);
  if (mode === "percentExceptReserved") return encodeURI(value).replace(/%5B/g, "[").replace(/%5D/g, "]");
  return value;
}

function form(separator: string, matrix = false): Encoder {
  return (key, value, options = {}) => {
    if (value == null) return;
    const pair = (k: string, v: string) => {
      const field = encodeURIComponentIfNeeded(k, options.charEncoding);
      return matrix && !v ? field : field + "=" + encode(v, options.charEncoding);
    };
    let parts: string[];
    if (Array.isArray(value)) {
      parts = options.explode
        ? value.map((item) => pair(key, format(item)))
        : [pair(key, value.map(format).join(separator))];
    } else if (isPlainObject(value)) {
      parts = options.explode
        ? Object.entries(value).map(([k, v]) => pair(k, encodeSimple(k, v) ?? ""))
        : [
            pair(
              key,
              Object.entries(value)
                .flatMap(([k, v]) => [k, format(v)])
                .join(separator),
            ),
          ];
    } else {
      parts = [pair(key, format(value))];
    }
    return matrix ? ";" + parts.join(";") : parts.join("&");
  };
}

function encodeURIComponentIfNeeded(key: string, encoding?: CharEncoding): string {
  return encoding && encoding !== "none" ? encodeURIComponent(key) : key;
}

export const encodeForm = form(",");
export const encodeSpaceDelimited = form(" ");
export const encodePipeDelimited = form("|");
export const encodeMatrix = form(",", true);

export function encodeBodyForm(key: string, value: unknown, options: Options = {}): string {
  if (value == null) return "";
  return encodeForm(key, options.explode ? value : format(value), options) ?? "";
}

function pathValue(value: unknown, sep: string, options: Options) {
  const part = (v: unknown) => encode(format(v), options.charEncoding);
  if (Array.isArray(value)) return value.map(part).join(sep);
  if (isPlainObject(value))
    return Object.entries(value)
      .map(([k, v]) => part(k) + (options.explode ? "=" : sep) + part(v))
      .join(sep);
  return part(value);
}

export function encodeSimple(_key: string, value: unknown, options: Options = {}) {
  return value == null ? undefined : pathValue(value, ",", options);
}
export function encodeLabel(_key: string, value: unknown, options: Options = {}) {
  return value == null ? undefined : "." + pathValue(value, ".", options);
}

export function encodeDeepObject(key: string, value: unknown, options: Options = {}): string | undefined {
  if (value == null) return;
  if (!isPlainObject(value)) throw new EncodingError("Expected object for " + key);
  const parts: string[] = [];
  function visit(name: string, item: unknown) {
    if (Array.isArray(item)) {
      for (const entry of item) visit(name, entry);
    } else if (isPlainObject(item)) {
      for (const [k, v] of Object.entries(item)) visit(name + "[" + k + "]", v);
    } else if (item != null) {
      parts.push(
        encodeURIComponentIfNeeded(name, options.charEncoding) +
          "=" +
          encode(format(item), options.charEncoding),
      );
    }
  }
  visit(key, value);
  return parts.join("&");
}
export const encodeDeepObjectObject = encodeDeepObject;

export function encodeJSON(key: string, value: unknown, options: Options = {}) {
  if (value === undefined) return;
  const prefix = options.explode ? "" : encodeURIComponentIfNeeded(key, options.charEncoding) + "=";
  return prefix + encode(JSON.stringify(value), options.charEncoding);
}

export function queryJoin(...parts: (string | undefined)[]): string {
  return parts.filter(Boolean).join("&");
}

export function queryEncoder(encoder: Encoder): BulkQueryEncoder {
  return (values, options = {}) =>
    queryJoin(
      ...Object.entries(values).map(([key, v]) => {
        if (v == null && options.allowEmptyValue?.includes(key)) return encodeURIComponent(key) + "=";
        return encoder(key, v, {
          explode: options.explode ?? true,
          charEncoding: options.charEncoding ?? "percent",
        });
      }),
    );
}

export const encodeJSONQuery = queryEncoder(encodeJSON);
export const encodeFormQuery = queryEncoder(encodeForm);
export const encodeSpaceDelimitedQuery = queryEncoder(encodeSpaceDelimited);
export const encodePipeDelimitedQuery = queryEncoder(encodePipeDelimited);
export const encodeDeepObjectQuery = queryEncoder(encodeDeepObject);

export function appendForm(data: FormData, key: string, value: unknown, fileName?: string): void {
  if (value == null) return;
  if (isBlobLike(value)) {
    if (fileName !== undefined) data.append(key, value, fileName);
    else data.append(key, value);
  } else data.append(key, String(value));
}

export async function normalizeBlob(value: Pick<Blob, "arrayBuffer" | "type">): Promise<Blob> {
  return value instanceof Blob ? value : new Blob([await value.arrayBuffer()], { type: value.type });
}
