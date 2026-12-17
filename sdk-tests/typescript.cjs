// Compare the declarations shipped to consumers, independently of sdk lock.
// Compile the generated checks with tsc --strict (not the generator's tsconfig).
const fs = require("node:fs");
const path = require("node:path");
const ts = require("typescript");
const assert = require("node:assert/strict");

const [reference, candidate] = process.argv.slice(2);
const printer = ts.createPrinter({ removeComments: true });
function parse(root, file) {
  return ts.createSourceFile(
    file,
    fs.readFileSync(path.join(root, file), "utf8"),
    ts.ScriptTarget.Latest,
    true,
  );
}
const print = (node) => printer.printNode(ts.EmitHint.Unspecified, node, node.getSourceFile());
const deprecated = (node) => ts.getJSDocTags(node).some((t) => t.tagName.text === "deprecated");
const fixture = require(process.env.BARTOLO_COMPAT_RELEASE);
const checks = [
  'import type { Orq as Ref } from "./reference/index.js";',
  'import type { Orq as New } from "@orq-ai/node";',
  "type Equal<A, B> = 0 extends 1 & A ? false : 0 extends 1 & B ? false : [A] extends [B] ? [B] extends [A] ? true : false : false;",
  "type Assert<T extends true> = T;",
];
let methods = 0,
  models = 0,
  outbound = 0,
  values = 0,
  functions = 0;

function walk(module, parts) {
  const file = "sdk/" + module + ".d.ts";
  const src = parse(reference, file);
  const imports = new Map();
  for (const n of src.statements.filter(ts.isImportDeclaration)) {
    for (const e of n.importClause?.namedBindings?.elements ?? []) {
      imports.set(e.name.text, n.moduleSpecifier.text.replace(/^\.\//, "").replace(/\.js$/, ""));
    }
  }
  const original = src.statements.find(ts.isClassDeclaration);
  for (const suffix of [".d.ts", ".lazy.d.ts"]) {
    const target = parse(candidate, "sdk/" + module + suffix).statements.find(ts.isClassDeclaration);
    assert.equal(target?.name.text, original.name.text, file);
    for (const member of original.members) {
      if (!ts.isMethodDeclaration(member) && !ts.isGetAccessor(member)) continue;
      const matched = target.members.find(
        (n) => n.kind === member.kind && n.name.text === member.name.text,
      );
      assert.ok(matched, file + " lacks " + member.name.text);
      assert.equal(print(matched), print(member), file + " · " + member.name.text);
      assert.equal(deprecated(matched), deprecated(member), file + " · " + member.name.text);
    }
  }
  for (const member of original.members) {
    if (ts.isGetAccessor(member)) {
      walk(imports.get(member.type.getText()), parts.concat(member.name.text));
    } else if (ts.isMethodDeclaration(member)) {
      const key = parts
        .concat(member.name.text)
        .map((part) => "[" + JSON.stringify(part) + "]")
        .join("");
      const signature = (root) => "[Parameters<" + root + key + ">, ReturnType<" + root + key + ">]";
      checks.push(
        "type CheckMethod" +
          methods++ +
          " = Assert<Equal<" +
          signature("Ref") +
          "," +
          signature("New") +
          ">>;",
      );
    }
  }
}

walk("sdk", []);
for (const name of fs.readdirSync(path.join(reference, "funcs")).filter((n) => n.endsWith(".d.ts"))) {
  const file = "funcs/" + name;
  const exports = (root) =>
    parse(root, file)
      .statements.filter((n) => ts.isFunctionDeclaration(n) || ts.isEnumDeclaration(n))
      .map((node) => [print(node), deprecated(node)]);
  assert.deepEqual(exports(candidate), exports(reference), file);
  functions++;
}
for (const ns of ["components", "operations", "errors"]) {
  const base = "models/" + ns + "/";
  checks.push("import type * as Ref_" + ns + ' from "./reference/' + base + 'index.js";');
  checks.push("import type * as New_" + ns + ' from "@orq-ai/node/' + base + 'index.js";');
  function checkValue(name) {
    const key = ns + "." + name;
    checks.push(
      "type CheckValue" + values++ + " = Assert<Equal<typeof Ref_" + key + ",typeof New_" + key + ">>;",
    );
  }
  for (const decl of parse(reference, base + "index.d.ts").statements) {
    assert.ok(ts.isExportDeclaration(decl) && decl.moduleSpecifier && !decl.exportClause);
    const file = base + decl.moduleSpecifier.text.slice(2).replace(/\.js$/, ".d.ts");
    const actual = parse(candidate, file);
    const symbols = new Map(
      actual.statements.filter((n) => n.name).map((n) => [n.name.text + ":" + n.kind, n]),
    );
    for (const def of parse(reference, file).statements) {
      if (!def.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)) continue;
      // Schema objects, enum values, constructors and JSON helpers also
      // expose types. Check both directions using the consumer-visible exports.
      if (ts.isVariableStatement(def)) {
        for (const value of def.declarationList.declarations) checkValue(value.name.text);
      } else if (ts.isFunctionDeclaration(def) || ts.isClassDeclaration(def) || ts.isEnumDeclaration(def)) {
        checkValue(def.name.text);
      }
      if (!(
        ts.isTypeAliasDeclaration(def) ||
        ts.isInterfaceDeclaration(def) ||
        ts.isClassDeclaration(def) ||
        ts.isEnumDeclaration(def)
      ))
        continue;
      const internal = ts.getJSDocTags(def).some((t) => t.tagName.text === "internal");
      const name = def.name.text;
      const match = symbols.get(name + ":" + def.kind);
      assert.ok(match, file + " lacks " + name);
      assert.equal(print(match), print(def), file + " · " + name);
      if (internal) {
        outbound++;
        continue;
      }
      const key = ns + "." + name;
      checks.push("type CheckModel" + models++ + " = Assert<Equal<Ref_" + key + ",New_" + key + ">>;");
    }
  }
}
// A future RC has no pinned fixture. Count its declarations from the
// published package and cross-check runtime exports in node_requests.
if (fixture.registry) {
  assert.ok(outbound > 0 && values > 0);
  fixture.model_exports = values;
  fs.writeFileSync(process.env.BARTOLO_COMPAT_RELEASE, JSON.stringify(fixture, null, 2) + "\n");
} else {
  assert.equal(outbound, fixture.ts_outbound);
  assert.equal(values, fixture.model_exports);
}
assert.equal(methods, fixture.methods);
assert.equal(functions, fixture.methods);
assert.equal(models, fixture.ts_types);
fs.writeFileSync("contract.ts", checks.join("\n") + "\n");
console.log({ methods, functions, models, outbound, values });
