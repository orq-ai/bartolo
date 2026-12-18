import { Client, SDKValidationError, type Pet } from "./src/index.js";
declare const process: { env: { SDK_URL: string } };

async function check() {
  const client = new Client({ serverURL: process.env.SDK_URL });
  const result = await client.messages.echo({
    body: {
      pet: { tag: "dog", name: "Spot" },
      values: ["seven", 7, false],
      units: { unit: "hour", amount: 2 },
      implicit: { tag: "Dog", name: "Scout" },
      detail: { points: 42 },
      tool: { kind: "openai:web_search" },
      color: "red",
    },
  });
  if (result.pet.tag !== "kitten" || result.pet.name !== "Spot") throw Error("mapped tag");
  const friends = result.pet.friends;
  if (result.color !== "#ff0000" || friends?.[0]?.tag !== "dog" || friends[0].name !== "Jo" ||
      !("$unknown" in friends[1]) || friends[1].$value.future !== true) throw Error("nested variants");
  const tag: "cat" | "kitten" = result.pet.tag;
  if (tag !== "kitten" || result.implicit.tag !== "Dog" || result.implicit.name !== "Scout") throw Error("implicit tag");
  if (result.units.unit !== "hour" || result.units.amount !== 2) throw Error("inferred tag");
  if (!("points" in result.detail) || result.detail.points !== 42) throw Error("object union");
  if (JSON.stringify(result.values) !== '["seven",7,false]') throw Error("scalar union");
  if (result.tool.kind !== "openai:web_search") throw Error("provider tag");
  const future = await client.messages.future();
  if (!("$unknown" in future) || future.$value.future !== true) throw Error("lost unknown variant");
  // @ts-expect-error a wire tag outside the declared mapping is not a request variant
  const wrong: Pet = { tag: "ferret", name: "New" };
  try {
    await client.messages.echo({ body: { ...result, pet: wrong } });
    throw Error("unknown input discriminator accepted");
  } catch (error) {
    if (!(error instanceof SDKValidationError)) throw error;
  }
}
void check();
