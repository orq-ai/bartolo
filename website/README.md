# Bartolo website

The landing page and documentation build to static files with Astro. The site lives in `website/` and has its own dependencies. You can build Bartolo and generate clients without installing them.

## Run locally

Use Node.js 24 and npm. From the repository root, run the following commands.

```sh
cd website
npm ci
npm run dev
```

Open the URL printed by Astro. The [quickstart](src/docs/quickstart.md) includes a [small OpenAPI document](public/openapi.yaml) and an optional [local API](public/shelf.mjs). Both downloads resolve to the local site when you view the quickstart on localhost. Stop the development server with `npm exec -- astro dev stop` if it runs in the background.

## Edit documentation

The public guides live in [src/docs](src/docs). The [repository docs](../docs) cover SDK design, implementation details, and extended examples. When a flag, configuration key, or generated API changes, check the generator’s help and output, then update the affected guides and reference examples in the same PR.

- Add a Markdown file under [src/docs](src/docs). The file name becomes the URL under `/docs/`. The special file `overview.md` serves `/docs/`.
- Set `title`, `description`, `group`, and a unique `order` in front matter. The optional `label` shortens the sidebar link. See the [content schema](src/content.config.ts) and the [CLI guide](src/docs/cli.md).
- Use second-level headings for sections. The site builds the page outline, previous and next links, and [search index](src/pages/search.json.ts) from the guides.
- Update the [release links](src/lib/site.ts) and [announcement](src/layouts/Site.astro) when the featured release changes. Keep the [landing page](src/pages/index.astro) examples in sync with the Shelf API.
- [extra.yaml](public/extra.yaml) is the SDK-only extension fixture. [managed.yaml](public/managed.yaml) adds explicitly mapped operations for Terraform and Kubernetes. Keep [the local server](public/shelf.mjs) compatible with both examples. The target picker switches to the managed schema when infrastructure is selected.
- The [unions guide](src/docs/unions.md) downloads the [cross-language fixture](../internal/sdkgen/testdata/unions.yaml) through a static Astro endpoint. Build the site inside a complete checkout so this input is present.
- Keep the notices for bundled fonts and icons in [third-party-notices.txt](public/third-party-notices.txt) up to date.
- The `svgo` override pins the patched selector parser used by Astro and the icon loader. Remove it once `npm ls css-what` resolves 8.1.0 or newer throughout the tree without the override.

## Check the production build

From `website/`, run the same checks as [CI](../.github/workflows/website.yml).

```sh
npm run check
npm run build
npm run deploy:check
```

`deploy:check` runs a Wrangler dry run against `dist/`. To inspect the built site, run `npm run preview`. To check Cloudflare redirects, custom headers, downloads, and the 404 page locally, run `npm exec -- wrangler dev --local` after the build.

## Publish to Cloudflare

Publication is manual. The workflow only checks the build and needs no Cloudflare credentials.

[wrangler.jsonc](wrangler.jsonc) configures a static Worker named `bartolo-website` with the custom domain `withbartolo.dev`. Before the first deployment, confirm that you are in the Cloudflare account that owns the zone and check the existing DNS records and routes for this hostname. Deploying applies the domain configuration.

When ready to publish, authenticate with `npm exec -- wrangler login`, confirm the account with `npm exec -- wrangler whoami`, and run `npm run deploy` from `website/`. This rebuilds the site before uploading it. Verify `/`, `/docs/quickstart/` and `/search.json` on the public domain. Check that `openapi.yaml`, `extra.yaml`, `managed.yaml`, `unions.yaml` and `shelf.mjs` download with their original file names.

See Cloudflare’s [static assets guide](https://developers.cloudflare.com/workers/static-assets/get-started/) and [custom domain documentation](https://developers.cloudflare.com/workers/configuration/routing/custom-domains/).
