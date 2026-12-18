import { getCollection } from "astro:content";

export const repo = "https://github.com/orq-ai/bartolo";
export const install = "go install github.com/orq-ai/bartolo@latest";
export const generators = [
  { title: "Command-line interfaces", icon: "ph:terminal-window", href: "/docs/cli/" },
  { title: "MCP servers", icon: "simple-icons:modelcontextprotocol", href: "/docs/mcp/" },
  { title: "Client SDKs", icon: "ph:package", href: "/docs/sdks/" },
];
export const releases = [
  { version: "v0.29.0", title: "Generate Go, TypeScript, and Python SDKs" },
  { version: "v0.28.0", title: "Stream server-sent events in the CLI" },
  { version: "v0.27.1", title: "Clarify how MCP credentials work" },
  { version: "v0.27.0", title: "Save file responses with --output-file" },
];

export function docURL(id: string) {
  return id === "overview" ? "/docs/" : `/docs/${id}/`;
}

export async function allDocs() {
  const pages = await getCollection("docs");
  return pages.sort((a, b) => a.data.order - b.data.order);
}
