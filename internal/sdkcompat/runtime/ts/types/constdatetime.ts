import * as z from "zod/v3";
export function constDateTime(value: string): z.ZodType<string, z.ZodTypeDef, unknown> {
  const time = Date.parse(value);
  return z.custom<string>(
    (v) => typeof v === "string" && Date.parse(v) === time,
    "Expected a date equivalent to " + value,
  );
}
