import * as z from "zod/v3";

export interface Env {
  ORQ_API_KEY?: string | undefined;
  ORQ_DEBUG?: boolean | undefined;
}

export const envSchema: z.ZodType<Env, z.ZodTypeDef, unknown> = z.object({
  ORQ_API_KEY: z.string().optional(),
  ORQ_DEBUG: z.preprocess(
    (v) => (typeof v === "string" ? /^(true|1|yes|on)$/i.test(v) : v),
    z.boolean().optional(),
  ),
});

let settings: Env | undefined;

export function env(): Env {
  const process = (globalThis as { process?: { env?: Record<string, string> } }).process;
  return (settings ??= envSchema.parse(process?.env ?? {}));
}

export function resetEnv(): void {
  settings = undefined;
}
