// Read declarations and model bindings from a trusted SDK source tree.
// No SDK module is loaded. The compiler API only parses source text.
const fs = require("node:fs");
const path = require("node:path");
const ts = require("typescript");
const root = process.argv[2];
const pkg = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8"));

function parse(file) {
  if (!/^(sdk|funcs|lib|models\/(?:components|operations|errors))\/[a-zA-Z_]\w*\.ts$/.test(file))
    throw Error("Invalid SDK module " + file);
  const full = path.join(root, "src", file);
  const source = ts.createSourceFile(file, fs.readFileSync(full, "utf8"), ts.ScriptTarget.Latest, true);
  if (source.parseDiagnostics.length) throw Error("Cannot parse " + full);
  return source;
}

const text = (node) => node.getText();
function visit(node, visitor) {
  visitor(node);
  ts.forEachChild(node, (child) => visit(child, visitor));
}
function members(expr) {
  if (!ts.isObjectLiteralExpression(expr)) throw Error("Expected object literal: " + text(expr));
  return Object.fromEntries(expr.properties.map((p) => [p.name.text, p.initializer]));
}
function string(node) {
  if (!node || !ts.isStringLiteral(node)) throw Error("Expected string literal in SDK metadata");
  return node.text;
}

function readFunction(module) {
  const file = parse("funcs/" + module + ".ts");
  const fn = file.statements.find((n) => ts.isFunctionDeclaration(n) && n.name.text === module);
  const impl = file.statements.find((n) => ts.isFunctionDeclaration(n) && n.name.text === "$do");
  if (!fn || !impl) throw Error("Unsupported functional client in " + module);
  const vars = {};
  const formJSON = [];
  let match, route;
  visit(impl.body, (n) => {
    if (ts.isVariableDeclaration(n) && ts.isIdentifier(n.name)) vars[n.name.text] = n.initializer;
    if (!ts.isCallExpression(n)) return;
    if (text(n.expression) === "M.match") match = n;
    if (["pathToFunc", "encodePath"].includes(text(n.expression))) route = string(n.arguments[0]);
    // Two arrays in the same form may use different wire formats. Only
    // fields explicitly passed through encodeJSON should become JSON parts.
    if (text(n.expression) === "appendForm") {
      const [, key, value] = n.arguments;
      if (ts.isCallExpression(value) && text(value.expression) === "encodeJSON") formJSON.push(string(key));
    }
  });
  const request = members(vars.requestRes.arguments[1]);
  const context = members(vars.context);
  if (
    !match ||
    !route ||
    !match.arguments.every((m) => ts.isCallExpression(m) && text(m.expression).startsWith("M."))
  ) {
    throw Error("Unsupported response binding in " + module);
  }

  const schema = vars.parsed ? text(vars.parsed.arguments[1]).replace(/\s/g, "") : "";
  const requestName = schema.match(/([\w.]+)\$outboundSchema/)?.[1];
  if (vars.parsed && !requestName) throw Error("Unsupported request model in " + module);
  const results = [];
  for (const call of match.arguments) {
    const kind = call.expression.name.text;
    if (kind === "fail") continue;
    const [status, parser, options] = call.arguments;
    const opts = options ? members(options) : {};
    const symbol = text(parser)
      .replace(/\s/g, "")
      .match(/([\w.]+)\$inboundSchema/)?.[1];
    const codes = ts.isArrayLiteralExpression(status) ? status.elements : [status];
    for (const code of codes) {
      if (!ts.isNumericLiteral(code)) throw Error("Unsupported response status in " + module);
      const media = opts.ctype
        ? string(opts.ctype)
        : kind === "sse"
          ? "text/event-stream"
          : kind === "nil"
            ? ""
            : "application/json";
      results.push({ status: code.text, media, model: kind === "nil" ? undefined : symbol });
    }
  }
  const override = file.statements.find(ts.isEnumDeclaration);
  let bodyKey = "";
  if (vars.body && vars.body.kind !== ts.SyntaxKind.NullKeyword && !ts.isNewExpression(vars.body)) {
    const body = ts.isConditionalExpression(vars.body) ? vars.body.whenFalse : vars.body;
    if (!ts.isCallExpression(body) || text(body.expression) !== "encodeJSON") {
      throw Error("Unsupported body binding in " + module);
    }
    const value = body.arguments[1];
    if (ts.isPropertyAccessExpression(value)) bodyKey = value.name.text;
    else if (text(value) !== "payload") throw Error("Unsupported body field in " + module);
  }
  const headers = members(vars.headers.arguments[0].arguments[0]);
  const accept = headers.Accept;
  return {
    id: string(context.operationID),
    verb: string(request.method),
    route,
    ts: {
      module,
      request: requestName,
      optional: !!fn.parameters[1]?.questionToken && fn.parameters[1].name.text === "request",
      override: override?.name.text,
      acceptNames: override?.members.map((m) => ({ name: m.name.text, value: string(m.initializer) })),
      bodyKey,
      formJSON,
      accept: string(ts.isBinaryExpression(accept) ? accept.right : accept),
      results,
    },
  };
}

const services = [];
function walk(module, group) {
  const file = parse("sdk/" + module + ".ts");
  const cls = file.statements.find(ts.isClassDeclaration);
  const imports = {};
  for (const n of file.statements.filter(ts.isImportDeclaration)) {
    for (const e of n.importClause?.namedBindings?.elements ?? []) {
      imports[e.name.text] = n.moduleSpecifier.text.replace(/\.js$/, "");
    }
  }
  const service = {
    module,
    group,
    name: cls.name.text,
    children: [],
    methods: [],
  };
  services.push(service);
  for (const m of cls.members) {
    if (ts.isGetAccessor(m)) {
      const type = text(m.type);
      const child = imports[type];
      if (!child?.startsWith("./")) throw Error("Unknown child service " + type);
      service.children.push({ name: m.name.text, class: type, module: child.slice(2) });
      walk(child.slice(2), group.concat(m.name.text));
    } else if (ts.isMethodDeclaration(m)) {
      let call;
      visit(m.body, (n) => {
        if (ts.isCallExpression(n) && imports[text(n.expression)]?.startsWith("../funcs/")) call = n;
      });
      if (!call) throw Error("Unknown service method " + module + "." + m.name.text);
      const binding = readFunction(imports[text(call.expression)].slice("../funcs/".length));
      service.methods.push({
        ...binding,
        name: m.name.text,
        arguments: call.arguments.slice(1, -1).map(text),
      });
    }
  }
}

// Produce an in-memory symbol graph. The importer discards the shapes after
// matching field, alias, enum and union names to their OpenAPI origins.
function shape(n) {
  if (ts.isTypeLiteralNode(n)) {
    if (n.members.length === 1 && ts.isIndexSignatureDeclaration(n.members[0]))
      return ["map", shape(n.members[0].type)];
    return Object.fromEntries(
      n.members.map((f) => [f.name?.text ?? "*", [!!f.questionToken, shape(f.type)]]),
    );
  }
  if (ts.isUnionTypeNode(n)) return ["or", ...n.types.map(shape)];
  if (ts.isArrayTypeNode(n)) return ["Array", shape(n.elementType)];
  if (ts.isTypeReferenceNode(n)) return [text(n.typeName), ...(n.typeArguments ?? []).map(shape)];
  if (ts.isParenthesizedTypeNode(n)) return shape(n.type);
  if (ts.isIntersectionTypeNode(n)) {
    const [branch, discriminator] = n.types;
    return ["tag", shape(branch), discriminator.members[0].name.text];
  }
  if (ts.isLiteralTypeNode(n) && ts.isStringLiteral(n.literal)) return JSON.stringify(n.literal.text);
  return text(n);
}

function scanModels() {
  const result = {};
  for (const area of ["components", "operations", "errors"]) {
    const dir = "models/" + area + "/";
    const index = parse(dir + "index.ts");
    for (const exp of index.statements) {
      if (!ts.isExportDeclaration(exp)) continue;
      const file = string(exp.moduleSpecifier).replace(/^\.\//, "").replace(/\.js$/, "");
      function entry(name) {
        return (result[area + "." + name] ??= { area, file, name });
      }
      for (const node of parse(dir + file + ".ts").statements) {
        if (!node.modifiers?.some((t) => t.kind === ts.SyntaxKind.ExportKeyword)) continue;
        if (ts.isTypeAliasDeclaration(node)) {
          const [name, suffix] = node.name.text.split("$");
          if (suffix === "Outbound") entry(name).wire = true;
          else entry(name).type = shape(node.type);
        } else if (ts.isClassDeclaration(node)) {
          entry(node.name.text).type = "class";
        } else if (ts.isVariableStatement(node)) {
          for (const decl of node.declarationList.declarations) {
            const [name, suffix] = decl.name.text.split("$");
            if (suffix === "inboundSchema") entry(name).in = true;
            else if (suffix === "outboundSchema") entry(name).out = true;
            else {
              const obj = ts.isAsExpression(decl.initializer)
                ? decl.initializer.expression
                : decl.initializer;
              entry(name).members = Object.fromEntries(
                obj.properties.map((p) => [JSON.parse(text(p.initializer)), p.name.text]),
              );
            }
          }
        } else if (ts.isFunctionDeclaration(node)) {
          const name = node.name.text;
          if (name.endsWith("FromJSON")) entry(text(node.type.typeArguments[0])).from = name;
          else if (name.endsWith("ToJSON")) entry(text(node.parameters[0].type)).to = name;
        }
      }
    }
  }
  return result;
}

const metadata = parse("lib/config.ts")
  .statements.filter(ts.isVariableStatement)
  .flatMap((stmt) => [...stmt.declarationList.declarations])
  .find((n) => n.name.text === "SDK_METADATA");
const headers = members(metadata.initializer.expression ?? metadata.initializer);
walk("sdk", []);
process.stdout.write(
  JSON.stringify({
    language: "typescript",
    package: pkg.name,
    version: pkg.version,
    client: services[0].name,
    services,
    discovery: scanModels(),
    userAgent: string(headers.userAgent),
    generatorVersion: string(headers.genVersion),
    dependencies: pkg.dependencies,
    peers: pkg.peerDependencies,
  }),
);
