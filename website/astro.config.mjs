import { defineConfig } from "astro/config";
import sitemap from "@astrojs/sitemap";
import icon from "astro-icon";
import { codeThemes } from "./src/lib/code-themes.ts";

export default defineConfig({
  site: "https://withbartolo.dev",
  devToolbar: { enabled: false },
  trailingSlash: "always",
  integrations: [icon({ iconDir: "public/icons" }), sitemap()],
  markdown: {
    shikiConfig: { themes: codeThemes },
  },
});
