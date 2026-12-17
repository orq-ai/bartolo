// Read declarations and model bindings from a trusted SDK source tree.
// No SDK module is loaded. The compiler API only parses source text.
const fs = require("node:fs");
const path = require("node:path");
const ts = require("typescript");
const root = process.argv[2];
const pkg = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8"));

function parse(file) {
  if (!/^(sdk|funcs)\/[a-zA-Z_]\w*\.ts$/.test(file)) throw Error("Invalid SDK module " + file);
  const full = path.join(root, "src", file);
  const source = ts.createSourceFile(file, fs.readFileSync(full, "utf8"), ts.ScriptTarget.Latest, true);
  if (source.parseDiagnostics.length) throw Error("Cannot parse " + full);
  return source;
}

const text = (node) => node.getText();
const signature = (node) => node.parameters.map(text).join(", ");
const declarations = (source) =>
  source.statements
    .filter(
      (node) => ts.isImportDeclaration(node) || ts.isExportDeclaration(node) || ts.isEnumDeclaration(node),
    )
    .map(text)
    .join("\n");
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

  // Capture the codec and argument mapping only. The new implementation
  // constructs URLs, parameters, headers, requests and retries from OpenAPI.
  let input = "undefined",
    schema = "";
  if (vars.parsed) {
    const [arg, parser] = vars.parsed.arguments;
    input = text(arg) === "input" ? text(vars.input) : text(arg);
    if (
      !ts.isArrowFunction(parser) ||
      !ts.isCallExpression(parser.body) ||
      !text(parser.body.expression).endsWith(".parse")
    ) {
      throw Error("Unsupported outbound codec in " + module);
    }
    schema = text(parser.body.expression.expression);
  }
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
      preamble: declarations(file),
      parameters: signature(fn),
      returns: text(fn.type),
      input,
      schema,
      bodyKey,
      formJSON,
      httpMeta: !!vars.responseFields,
      accept: string(ts.isBinaryExpression(accept) ? accept.right : accept),
      matchers: match.arguments.map(text),
      resultTypes: match.typeArguments.map(text),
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
    preamble: declarations(file),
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
        parameters: signature(m),
        returns: text(m.type),
        arguments: call.arguments.map(text),
      });
    }
  }
}

walk("sdk", []);
process.stdout.write(
  JSON.stringify({
    language: "typescript",
    package: pkg.name,
    version: pkg.version,
    client: services[0].name,
    services,
    dependencies: pkg.dependencies,
    peers: pkg.peerDependencies,
  }),
);
