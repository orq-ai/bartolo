// Rules are generated from OpenAPI. Named references are resolved lazily so
// recursive types need no initialization order and no external runtime.
export type Rule = {
  kind: string;
  nullable?: boolean;
  item?: Rule;
  min?: number;
  max?: number;
  exclusiveMin?: boolean;
  exclusiveMax?: boolean;
  multipleOf?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
};

type Field = {
  name: string;
  wire: string;
  type: Rule;
  required?: boolean;
  readOnly?: boolean;
  writeOnly?: boolean;
};

interface Codec {
  fields?: Field[];
  closed?: boolean;
  extra?: Rule;
  enum?: unknown[];
  variants?: Rule[];
  tagged?: boolean;
  oneOf?: boolean;
  property?: string;
  tags?: Record<string, Rule>;
  tagPatterns?: { pattern: string; rule: Rule }[];
  collection?: Rule;
}

export type Codecs = Record<string, Codec>;
type Values = Record<string, unknown>;

export class SDKValidationError extends TypeError {
  constructor(
    readonly path: string,
    message: string,
  ) {
    super(path + ": " + message);
    this.name = "SDKValidationError";
  }
}

export function record(value: unknown): value is Values {
  return typeof value === "object" && value !== null && !Array.isArray(value) && !(value instanceof Blob);
}

function length(rule: Rule, size: number, path: string) {
  if (rule.minLength !== undefined && size < rule.minLength)
    throw new SDKValidationError(path, "length must be at least " + rule.minLength);
  if (rule.maxLength !== undefined && size > rule.maxLength)
    throw new SDKValidationError(path, "length must be at most " + rule.maxLength);
}

function numeric(rule: Rule, value: number, path: string) {
  if (!Number.isFinite(value) || (rule.kind === "integer" && !Number.isInteger(value)))
    throw new SDKValidationError(path, "expected a finite " + rule.kind);
  if (rule.min !== undefined && (value < rule.min || (rule.exclusiveMin && value === rule.min)))
    throw new SDKValidationError(path, "below minimum");
  if (rule.max !== undefined && (value > rule.max || (rule.exclusiveMax && value === rule.max)))
    throw new SDKValidationError(path, "above maximum");
  if (rule.multipleOf && rule.multipleOf > 0) {
    const n = value / rule.multipleOf;
    if (!Number.isFinite(n) || Math.abs(n - Math.round(n)) > Number.EPSILON * Math.max(1, Math.abs(n)))
      throw new SDKValidationError(path, "expected a multiple of " + rule.multipleOf);
  }
  return value;
}

// Prefer a discriminator, then try the alternatives with the most matching
// keys first. A branch is chosen only after validating its whole value.
function alternatives(codecs: Codecs, codec: Codec, value: unknown, outbound: boolean): Rule[] {
  const variants = codec.variants!;
  if (!record(value)) return variants;
  const input = outbound ? "name" : "wire";
  const ranked: { rule: Rule; score: number }[] = [];
  for (const rule of variants) {
    const fields = codecs[rule.kind]?.fields ?? [];
    if (codec.property && codec.tags) {
      const field = fields.find((f) => f.wire === codec.property);
      const key = field?.[input] ?? codec.property;
      if (Object.hasOwn(value, key)) {
        const tag = value[key];
        if (tag != null && typeof tag !== "object" && Object.hasOwn(codec.tags, String(tag)))
          return [codec.tags[String(tag)]!];
        if (typeof tag === "string")
          for (const match of codec.tagPatterns ?? [])
            if (new RegExp(match.pattern).test(tag)) return [match.rule];
      }
    }
    const score = fields.reduce((n, field) => n + Number(Object.hasOwn(value, field[input])), 0);
    ranked.push({ rule, score });
  }
  if (codec.tagged) return [];
  return ranked.sort((a, b) => b.score - a.score).map((v) => v.rule);
}

function object(codecs: Codecs, codec: Codec, value: Values, outbound: boolean, path: string): Values {
  const output: Values = Object.create(null);
  const known = new Set<string>();
  for (const field of codec.fields!) {
    const key = outbound ? field.name : field.wire;
    known.add(key);
    if (outbound ? field.readOnly : field.writeOnly) continue;
    if (!Object.hasOwn(value, key) || value[key] === undefined) {
      if (field.required) throw new SDKValidationError(path + "." + key, "required field is missing");
      continue;
    }
    output[outbound ? field.wire : field.name] = convert(
      codecs,
      field.type,
      value[key],
      outbound,
      path + "." + key,
    );
  }
  for (const [key, v] of Object.entries(value)) {
    if (known.has(key) || v === undefined) continue;
    if (codec.closed) throw new SDKValidationError(path + "." + key, "unexpected property");
    if (!Object.hasOwn(output, key))
      output[key] = convert(codecs, codec.extra, v, outbound, path + "." + key);
  }
  return { ...output };
}

export function convert(
  codecs: Codecs,
  rule: Rule | undefined,
  value: unknown,
  outbound: boolean,
  path = outbound ? "request" : "response",
  parents: string[] = [],
): unknown {
  if (!rule || rule.kind === "any" || (value === null && rule.nullable)) return value;
  const codec = Object.hasOwn(codecs, rule.kind) ? codecs[rule.kind] : undefined;
  if (codec?.collection) rule = codec.collection;
  if (codec?.enum) {
    if (codec.enum.includes(value)) return value;
    throw new SDKValidationError(path, "expected a member of " + rule.kind);
  }
  if (codec?.variants) {
    if (parents.includes(rule.kind)) throw new SDKValidationError(path, "cyclic union");
    const next = [...parents, rule.kind];
    const variants = alternatives(codecs, codec, value, outbound);
    if (codec.tagged && !variants.length && record(value)) {
      if (!outbound) return { $unknown: true, $value: value };
      throw new SDKValidationError(path, "missing or unknown discriminator");
    }
    if (variants.length === 1) return convert(codecs, variants[0], value, outbound, path, next);
    const matches: unknown[] = [];
    for (const variant of variants) {
      try {
        const result = convert(codecs, variant, value, outbound, path, next);
        if (!codec.oneOf) return result;
        matches.push(result);
      } catch (error) {
        if (!(error instanceof SDKValidationError)) throw error;
      }
    }
    if (matches.length === 1) return matches[0];
    if (matches.length > 1) throw new SDKValidationError(path, "ambiguous oneOf " + rule.kind);
    throw new SDKValidationError(path, "no matching variant of " + rule.kind);
  }
  if (codec?.fields && record(value)) return object(codecs, codec, value, outbound, path);
  switch (rule.kind) {
    case "array":
      if (Array.isArray(value)) {
        length(rule, value.length, path);
        return value.map((v, i) => convert(codecs, rule.item, v, outbound, path + "[" + i + "]"));
      }
      break;
    case "map":
      if (record(value)) {
        return Object.fromEntries(
          Object.entries(value).map(([k, v]) => [
            k,
            convert(codecs, rule.item, v, outbound, path + "." + k),
          ]),
        );
      }
      break;
    case "string":
      if (typeof value === "string") {
        if (rule.minLength !== undefined || rule.maxLength !== undefined)
          length(rule, [...value].length, path);
        if (rule.pattern && !new RegExp(rule.pattern).test(value))
          throw new SDKValidationError(path, "pattern mismatch");
        return value;
      }
      break;
    case "binary":
      if (value instanceof Blob) return value;
      break;
    case "integer":
    case "number":
      if (typeof value === "number") return numeric(rule, value, path);
      break;
    case "boolean":
      if (typeof value === "boolean") return value;
      break;
  }
  throw new SDKValidationError(path, "expected " + rule.kind);
}
