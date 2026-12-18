export type Params = Partial<Record<string, string | number>>;

export function pathToFunc(
  pathPattern: string,
  options: {
    charEncoding?: "percent" | "none";
    rejectDotSegments?: boolean;
  } = {},
) {
  const pattern = pathPattern.replace(/^\/+/, "");
  return (params: Params = {}): string => {
    const path = pattern.replace(/\{([^{}]+)\}/g, (_, key) => {
      const value = Object.hasOwn(params, key) ? params[key] : undefined;
      if (typeof value !== "string" && typeof value !== "number") {
        throw new Error("Missing or invalid path parameter " + key);
      }
      return options.charEncoding === "percent" ? encodeURIComponent(String(value)) : String(value);
    });
    if (
      options.rejectDotSegments &&
      (/[?#]/.test(path) || path.split(/[\\/]/).some((part) => /^(?:\.|%2e){1,2}$/i.test(part)))
    ) {
      throw new Error("Invalid URL path");
    }
    return path;
  };
}
