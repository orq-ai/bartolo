import * as z from "zod/v3";
import { type Unrecognized, unrecognized } from "./unrecognized.js";
export type ClosedEnum<T extends Readonly<Record<string, string | number>>> = T[keyof T];

type Values = Record<string, string | number>;
export type OpenEnum<T extends Readonly<Values>> =
  ClosedEnum<T> | Unrecognized<ClosedEnum<T> extends number ? number : string>;

function enumParser<T extends Values>(values: T, parser: z.ZodString | z.ZodNumber) {
  const known = new Set(Object.values(values));
  return parser.transform((value) =>
    known.has(value) ? value : unrecognized(value),
  ) as unknown as z.ZodType<OpenEnum<T>, z.ZodTypeDef, unknown>;
}

export function inboundSchema<T extends Record<string, string>>(values: T) {
  return enumParser(values, z.string());
}
export function inboundSchemaInt<T extends Values>(values: T) {
  return enumParser(values, z.number());
}
export function outboundSchema<T extends Record<string, string>>(_: T) {
  return z.string() as unknown as z.ZodType<string, z.ZodTypeDef, OpenEnum<T>>;
}
export function outboundSchemaInt<T extends Values>(_: T) {
  return z.number() as unknown as z.ZodType<number, z.ZodTypeDef, OpenEnum<T>>;
}
