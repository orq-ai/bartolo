import { defineCollection } from "astro:content";
import { glob } from "astro/loaders";
import { z } from "astro/zod";

const docs = defineCollection({
  loader: glob({ base: "./src/docs", pattern: "**/*.md" }),
  schema: z.object({
    title: z.string(),
    description: z.string(),
    label: z.string().optional(),
    group: z.enum(["Start here", "Generators", "SDK guides", "Customize", "Reference"]),
    order: z.number(),
  }),
});

export const collections = { docs };
