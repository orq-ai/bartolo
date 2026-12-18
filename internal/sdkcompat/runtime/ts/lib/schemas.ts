import * as z from "zod/v3";
import { SDKValidationError } from "../models/errors/sdkvalidationerror.js";
import { ERR, OK, type Result } from "../types/fp.js";
import { EventStream } from "./event-streams.js";

export { z };

type Schema = z.ZodTypeAny;
type Field = [name: string, wireName: string, schema: Schema];
type Meta = { request: Request; response: Response; body: string };

export function messageFor(value: unknown, _meta: Meta): string {
  const err = value as { message?: string; error?: { message?: string } };
  return err.message || err.error?.message || "API error occurred: " + JSON.stringify(value);
}

// Resolve references after module initialization, including mutually recursive
// models. Each parser is compiled at most once.
function codec<O, I>(build: () => Schema): z.ZodType<O, z.ZodTypeDef, I> {
  let schema: Schema | undefined;
  return z.lazy(() => (schema ??= build()));
}

function object(out: boolean, fields: Field[], additional?: Schema, closed = false): Schema {
  const shape = Object.create(null) as Record<string, Schema>;
  const labels = new Map<string, string>();
  for (const [name, wire, schema] of fields) {
    const key = out ? name : wire;
    shape[key] = schema;
    labels.set(key, out ? wire : name);
  }
  if (out && additional) shape["additionalProperties"] = z.record(additional).optional();
  let parser: Schema = closed ? z.object(shape).strict() : z.object(shape);
  if (!out && additional) parser = z.object(shape).catchall(additional);
  return parser.transform((value: Record<string, unknown>) => {
    const entries: [string, unknown][] = [],
      extra: [string, unknown][] = [];
    for (const [key, v] of Object.entries(value)) {
      if (labels.has(key)) entries.push([labels.get(key)!, v]);
      else if (!out && additional) extra.push([key, v]);
    }
    if (out && additional) return { ...(value["additionalProperties"] ?? {}), ...Object.fromEntries(entries) };
    if (extra.length) entries.push(["additionalProperties", Object.fromEntries(extra)]);
    return Object.fromEntries(entries);
  });
}

function union(choices: Schema[]): Schema {
  if (!choices.length) return z.never();
  if (choices.length === 1) return choices[0]!;
  return z.union(choices as [Schema, Schema, ...Schema[]]);
}

function failure<T>(parser: Schema, ErrorType: new (data: any, meta: Meta) => T): Schema {
  return z
    .intersection(
      parser,
      z.object({
        request$: z.instanceof(Request),
        response$: z.instanceof(Response),
        body$: z.string(),
      }),
    )
    .transform(
      ({ request$, response$, body$, ...value }) =>
        new ErrorType(value, { request: request$, response: response$, body: body$ }),
    );
}

function read<T>(schema: z.ZodType<T, z.ZodTypeDef, unknown>, json: string): Result<T, SDKValidationError> {
  try {
    return OK(schema.parse(JSON.parse(json)));
  } catch (error) {
    return ERR(new SDKValidationError("Invalid JSON response", error, json));
  }
}

function stream(parser: Schema) {
  return z.instanceof(ReadableStream<Uint8Array>).transform((body) => EventStream.decode(body, parser));
}

const blob = z.custom<Blob>((value) => typeof Blob !== "undefined" && value instanceof Blob);
const bytes = z.custom(
  (value) => value instanceof ArrayBuffer || value instanceof Uint8Array || value instanceof ReadableStream,
);

export const v = {
  codec,
  object,
  union,
  failure,
  read,
  stream,
  blob,
  upload: z.object({ fileName: z.string(), content: z.union([bytes, blob]) }),
  values: (values: unknown[]) => z.custom((value) => values.includes(value)),
  eventData: z.unknown().transform((value, ctx) => {
    if (typeof value !== "string") return value;
    try {
      return JSON.parse(value);
    } catch {
      ctx.addIssue({ code: "custom", message: "Invalid JSON event data" });
      return z.NEVER;
    }
  }),
  toDateString: z.date().transform((date) => date.toISOString()),
  fromDateString: z
    .string()
    .refine((value) => !Number.isNaN(Date.parse(value)), "Invalid date-time")
    .transform((value) => new Date(value)),
  headers: (parser: Schema) =>
    z
      .object({
        Headers: z.record(z.array(z.string())).default({}),
        Result: parser,
      })
      .transform(({ Headers, Result }) => ({ headers: Headers, result: Result })),
};

export function lazySchema<T extends object>(factory: () => T): T {
  let schema: T | undefined;
  const resolve = () => (schema ??= factory());
  return new Proxy({} as T, {
    get: (_, key) => Reflect.get(resolve(), key),
    has: (_, key) => Reflect.has(resolve(), key),
    getPrototypeOf: () => Object.getPrototypeOf(resolve()),
    ownKeys: () => Reflect.ownKeys(resolve()),
    getOwnPropertyDescriptor: (_, key) => Reflect.getOwnPropertyDescriptor(resolve(), key),
  });
}

export function parse<I, O>(value: I, fn: (x: I) => O, message: string): O {
  try {
    return fn(value);
  } catch (error) {
    throw new SDKValidationError(message, error, value);
  }
}

export function safeParse<I, O>(value: I, fn: (x: I) => O, message: string): Result<O, SDKValidationError> {
  try {
    return OK(parse(value, fn, message));
  } catch (error) {
    return ERR(error as SDKValidationError);
  }
}

export function collectExtraKeys<S extends z.ZodRawShape, C extends z.ZodTypeAny, K extends string>(
  obj: z.ZodObject<S, "strip", C>,
  extrasKey: K,
  optional: boolean,
) {
  type Output = z.output<z.ZodObject<S, "strict">> & Record<K, Record<string, z.output<C>>>;
  return obj.transform((input): Output => {
    const entries = Object.entries(input);
    const rest = entries.filter(([key]) => !Object.hasOwn(obj.shape, key));
    const known = Object.fromEntries(entries.filter(([key]) => Object.hasOwn(obj.shape, key)));
    if (!optional || rest.length) known[extrasKey] = Object.fromEntries(rest);
    return known as Output;
  });
}
