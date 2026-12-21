---
title: "Migrate a published SDK"
description: "Preserve the public names and call signatures of a supported TypeScript or Python SDK while moving generation to Bartolo."
group: "Customize"
order: 38
label: "SDK migration"
---

## Check the source layout

Use this route if customers already depend on specific names, imports, and argument order. For new clients, use the [native SDK generators](/docs/sdks/).

The importer supports the Speakeasy layouts used by [Orq Node](https://github.com/orq-ai/orq-node/tree/v4.19.18) and [Orq Python](https://github.com/orq-ai/orq-python/tree/v4.19.18). Its verified profile covers a single bearer scheme, path and query parameters, and JSON or multipart bodies. Check coverage against your own release before changing generators.

## Capture the contract

In a separate directory, place a trusted SDK checkout containing `src/` in `reference/node` or `reference/python`. Use the OpenAPI file from that exact release. For import, Node must be able to resolve TypeScript, and Python needs 3.11 or newer.

```sh
npm install --ignore-scripts --no-save typescript@5.9.3
bartolo sdk lock reference/node/openapi.yaml \
  --language typescript --from reference/node --output locks/typescript

bartolo sdk lock reference/python/openapi.yaml \
  --language python --from reference/python --output locks/python
```

Run only the command for each SDK you maintain. Review and commit each `contract.json`. It records public naming and bindings. Subsequent generation uses the contract and your OpenAPI schema to build models, validators, and transport.

## Generate a candidate

```sh
bartolo sdk generate reference/node/openapi.yaml \
  --language typescript --lock locks/typescript \
  --output candidate/node
```

For Python use `--language python`, the matching schema, and `--lock locks/python`. Leave out `sdk.operations` and `type_names` when a lock is configured. The profile already fixes the package identity and published methods.

You can [add SDK-only methods](/docs/custom-code/#extend-sdks) with `sdk.extra_spec` or `--extra-spec extra.yaml` while generating from a locked profile. Use the original upstream schemas for `sdk lock` and `sdk update-lock`. Keep the extra methods in the local fragment and test them alongside the published calls.

Locked TypeScript clients expose Zod schemas. Python clients expose Pydantic models. To enforce tighter model constraints, evaluate `strict_validation: true` in the relevant language block against existing customer payloads first.

## Keep integrations

Preserve your application’s own package files, hooks, and integrations. In the Orq layout, Node uses `src/hooks/global.ts` and `langchain/`. Python keeps hooks and integrations such as `_hooks/globalhook.py`, `traced/`, and `langchain/` inside its import package. Bring them over after the first generation if the candidate is in a new directory.

Build the npm archive or wheel. Install it separately from the released package and run the same consumer code against both. Compare imports, types, validation failures, outbound requests, errors, streaming, and integration behavior.

## Move to a new schema

Retain the previous lock until you have reviewed the changes. This example updates the TypeScript profile in a new directory.

```sh
bartolo sdk diff release.yaml next.yaml --fail-on-breaking
bartolo sdk update-lock release.yaml next.yaml \
  --language typescript --lock locks/typescript \
  --output next-locks/typescript
bartolo sdk generate next.yaml --language typescript \
  --lock next-locks/typescript --output candidate/next
```

Review any breaking changes before proceeding. A lock cannot automatically reconcile every change to routes, security, or parameter shapes. For worked examples and limitations, see the [package compatibility guide](https://github.com/orq-ai/bartolo/blob/main/docs/sdk-packages.md).
