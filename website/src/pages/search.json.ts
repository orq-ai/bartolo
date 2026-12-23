import type { APIRoute } from "astro";
import { render } from "astro:content";
import { allDocs, docURL } from "../lib/site";

export const GET: APIRoute = async () => {
  const sections = [];
  for (const page of await allDocs()) {
    const { headings } = await render(page);
    const blocks = (page.body ?? "").split(/^## .+$/m);
    const titles = headings.filter((heading) => heading.depth === 2);
    for (const [i, block] of blocks.entries()) {
      const heading = titles[i - 1];
      // Keep example code searchable, but rank a field's explanation above its use.
      const examples: string[] = [];
      const prose = block.replace(/^```[^\n]*\n([\s\S]*?)^```/gm, (_, code) => {
        examples.push(code);
        return " ";
      });
      sections.push({
        title: page.data.title,
        section: heading?.text ?? "",
        href: docURL(page.id) + (heading ? "#" + heading.slug : ""),
        text: ((i === 0 ? page.data.description + " " : "") + prose)
          .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
          .replace(/^\|[-: |]+\|$/gm, "")
          .replace(/^#{1,6}\s+/gm, "").replace(/[`*|]+/g, "").replace(/[ \t]+/g, " ").trim(),
        code: examples.join(" ").replace(/\s+/g, " ").trim(),
      });
    }
  }
  return Response.json(sections);
};
