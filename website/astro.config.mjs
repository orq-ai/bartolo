import { defineConfig } from "astro/config";
import sitemap from "@astrojs/sitemap";
import icon from "astro-icon";

export default defineConfig({
  site: "https://withbartolo.dev",
  devToolbar: { enabled: false },
  trailingSlash: "always",
  integrations: [icon({ iconDir: "public/icons" }), sitemap()],
  markdown: {
    shikiConfig: { theme: "github-light" },
  },
});
