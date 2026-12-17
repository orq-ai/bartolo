"""Read the public surface of a Python SDK without importing the package."""

import ast
import json
import re
import sys
from pathlib import Path

import tomllib

root = Path(sys.argv[1])
project = tomllib.loads((root / "pyproject.toml").read_text())["project"]
(entry,) = (root / "src").glob("*/sdk.py")
package = entry.parent.name
services = []
classes = {}


def kwargs(call):
    return {arg.arg: arg.value for arg in call.keywords}


def value(expr):
    return ast.literal_eval(expr)


def expr(node):
    return ast.unparse(node) if node is not None else ""


def symbol(node):
    match = re.search(r"models_?\.(\w+)", expr(node))
    return match[1] if match else ""


def response(branch):
    status, content = map(value, branch.test.args[1:])
    last = branch.body[-1]
    result = {"status": status, "media": content}
    for node in ast.walk(branch):
        if isinstance(node, ast.Call) and expr(node.func) == "unmarshal_json_response":
            result["model"] = symbol(node.args[0])
    if isinstance(last, ast.Raise):
        result["kind"] = "error" if "model" in result else "default"
        result["wrapper"] = symbol(last.exc.func)
    elif isinstance(last, ast.Return):
        call = last.value
        if isinstance(call, ast.Call):
            name = expr(call.func)
            if name == "unmarshal_json_response":
                result["kind"] = "json"
            elif name == "eventstreaming.EventStream":
                result["kind"] = "stream"
                args = kwargs(call)
                result["required"] = value(args["data_required"]) if "data_required" in args else True
                if "sentinel" in args:
                    result["sentinel"] = value(args["sentinel"])
            elif "result" in kwargs(call) and "headers" in kwargs(call):
                result.update(kind="headers", wrapper=symbol(call.func))
            else:
                raise ValueError(f"Unknown response factory {name}")
        else:
            result["kind"] = {"": "empty", "None": "empty", "http_res": "raw", "http_res.text": "text"}[
                expr(call)
            ]
    else:
        raise ValueError("Unsupported response codec")
    return result


def unpack(node):
    if isinstance(node, ast.Subscript):
        return expr(node.value), list(node.slice.elts) if isinstance(node.slice, ast.Tuple) else [node.slice]
    return expr(node), []


def model_shape(node):
    name, args = unpack(node)
    if name in {"Annotated", "SerializeAsAny", "Optional", "Nullable", "OptionalNullable", "NotRequired"}:
        return model_shape(args[0])
    if name in {"List", "Iterable", "Set"}:
        return ["Array", model_shape(args[0])]
    if name in {"Dict", "Mapping"}:
        return ["map", model_shape(args[-1])]
    if name == "Union":
        return ["or", *[model_shape(a) for a in args]]
    if name == "Literal":
        return json.dumps(value(args[0]))
    if name in {"str", "int", "float", "bool", "Any", "datetime"}:
        return {
            "str": "string",
            "int": "integer",
            "float": "number",
            "bool": "boolean",
            "Any": "any",
            "datetime": "string",
        }[name]
    if name.startswith("eventstreaming."):
        return ["EventStream", model_shape(args[0])]
    if isinstance(node, ast.Constant):
        return [node.value]
    return [name]


def scan_models():
    inventory = {}
    typed = set()
    dicts = {}
    for path in sorted((entry.parent / "models").glob("*.py")):
        if path.stem == "__init__":
            continue
        tree = ast.parse(path.read_bytes())
        for node in tree.body:
            if isinstance(node, ast.ClassDef):
                name = node.name
            elif isinstance(node, ast.Assign):
                name = expr(node.targets[0])
            else:
                continue
            if name.endswith("TypedDict"):
                base = name.removesuffix("TypedDict")
                typed.add(base)
                if isinstance(node, ast.Assign) and isinstance(node.value, ast.Call):
                    dicts[base] = model_shape(node.value.args[1])
                continue
            item = {"area": "", "file": path.stem, "name": name}
            if isinstance(node, ast.ClassDef):
                if expr(node.bases[0]) != "BaseModel":
                    item["type"] = "class"
                else:
                    fields, aliases = {}, {}
                    for field in node.body:
                        if not isinstance(field, ast.AnnAssign):
                            continue
                        label = field.target.id
                        if label == "__pydantic_extra__":
                            continue
                        fields[label] = [field.value is not None, model_shape(field.annotation)]
                        for call in ast.walk(field.annotation):
                            if isinstance(call, ast.Call) and expr(call.func) == "pydantic.Field":
                                if "alias" in kwargs(call):
                                    aliases[label] = value(kwargs(call)["alias"])
                    item["type"] = fields
                    if aliases:
                        item["aliases"] = aliases
                    if {"file_name", "content", "content_type"} == fields.keys():
                        item["role"] = "file"
            elif isinstance(node.value, ast.Call) and expr(node.value.func) == "TypeAliasType":
                item["type"] = model_shape(node.value.args[1])
                variants = item["type"][1:]
                if any("eventstreaming." in expr(a) for a in node.value.args):
                    item["role"] = "media"
                    item["cases"] = [
                        {"index": 0, "ref": variants[0][0]},
                        {"index": 1, "ref": variants[1][1][1][0], "tag": "EventStream"},
                    ]
                if variants and variants[0] == ["httpx.Response"]:
                    item["role"] = "media"
                    item["cases"] = [{"index": i, "tag": "ReadableStream"} for i in range(len(variants))]
            elif isinstance(node.value, ast.Subscript):
                kind, args = unpack(node.value)
                if kind == "Literal":
                    item["type"] = ["ClosedEnum"]
                    item["members"] = {str(value(a)): "" for a in args}
                elif kind == "Annotated":
                    item["type"] = model_shape(args[0])
                    item["tagged"] = True
                else:
                    raise ValueError(f"Unknown alias {name}")
            elif isinstance(node.value, ast.Name):
                item["type"] = [node.value.id]
            else:
                continue
            inventory[name] = item
    for name in typed:
        item = inventory[name]
        item["typed"] = True
        if item.get("tagged"):
            order = [x[0].removesuffix("TypedDict") for x in dicts[name][1:]]
            if order != [x[0] for x in item["type"][1:]]:
                item["dictOrder"] = order
    return inventory


def request_fields(call, args):
    paths = {}

    def visit(node, path):
        if isinstance(node, ast.Call) and expr(node.func).startswith(("models.", "models_.")):
            for kw in node.keywords:
                visit(kw.value, [*path, kw.arg])
            return
        names = {n.id for n in ast.walk(node) if isinstance(n, ast.Name)} & args
        if len(names) != 1:
            raise ValueError(f"Unknown request argument for {path}")
        paths[names.pop()] = path

    if call:
        if expr(call.func) == "cast":
            paths["request"] = []
        else:
            visit(call, [])
    if set(paths) != args:
        raise ValueError("Unbound arguments " + repr(args - paths.keys()))
    return paths


def operation(fn, twin):
    assigns = {expr(x.targets[0]): x.value for x in fn.body if isinstance(x, ast.Assign)}
    request = kwargs(assigns["req"])
    do = kwargs(assigns["http_res"])
    hook = kwargs(do["hook_ctx"])
    call = assigns.get("request")
    accept = request["accept_header_value"]
    codecs = [
        response(x)
        for x in fn.body
        if isinstance(x, ast.If)
        and isinstance(x.test, ast.Call)
        and expr(x.test.func) == "utils.match_response"
    ]
    excluded = {"timeout_ms", "retries", "http_headers", "server_url", "accept_header_override"}
    args = [a.arg for a in fn.args.kwonlyargs if a.arg not in excluded]
    binding = {
        "request": symbol(call),
        "paths": request_fields(call, set(args)),
        "accept": value(accept.orelse if isinstance(accept, ast.IfExp) else accept),
        "results": [c for c in codecs if c["kind"] != "default"],
    }
    if isinstance(accept, ast.IfExp):
        override = next(a for a in fn.args.kwonlyargs if a.arg == "accept_header_override")
        binding["override"] = expr(override.annotation.slice)
        binding["response"] = symbol(fn.returns)
    if expr(fn.args) != expr(twin.args):
        raise ValueError(f"Different async arguments for {fn.name}")
    return {
        "name": fn.name,
        "arguments": args,
        "id": value(hook["operation_id"]),
        "verb": value(request["method"]),
        "route": value(request["path"]),
        "py": binding,
    }


for file in sorted(entry.parent.glob("*.py")):
    tree = ast.parse(file.read_bytes())
    for cls in tree.body:
        if isinstance(cls, ast.ClassDef) and any(expr(base) == "BaseSDK" for base in cls.bases):
            classes[cls.name] = (file.stem, tree, cls)


def walk(name, group):
    module, tree, cls = classes[name]
    service = {
        "module": module,
        "group": group,
        "name": name,
        "children": [],
        "methods": [],
    }
    services.append(service)
    async_methods = {n.name: n for n in cls.body if isinstance(n, ast.AsyncFunctionDef)}
    for node in cls.body:
        if isinstance(node, ast.AnnAssign):
            ref = node.annotation
            child = value(ref) if isinstance(ref, ast.Constant) else expr(ref)
            if child not in classes:
                continue
            key = node.target.id
            service["children"].append({"name": key, "class": child, "module": classes[child][0]})
            walk(child, group + [key])
        if not isinstance(node, ast.FunctionDef):
            continue
        if node.name.startswith("_") or node.name == "dynamic_import":
            continue
        service["methods"].append(operation(node, async_methods[node.name + "_async"]))


(client,) = (n for n, (mod, _, _) in classes.items() if mod == "sdk")
walk(client, [])
if {s["name"] for s in services} != set(classes):
    raise ValueError("Unreachable SDK services")
versions = {
    expr(a.target): value(a.value)
    for a in ast.parse((entry.parent / "_version.py").read_bytes()).body
    if isinstance(a, ast.AnnAssign) and isinstance(a.value, ast.Constant)
}

# The distribution can be a pre-release stamped during packaging. The
# installed wheel exposes its normalized PEP 440 version to Python callers.
version = re.sub(
    r"^(\d+\.\d+\.\d+)[.-]?(a|b|rc)[._-]?(\d+)",
    r"\1\2\3",
    versions.get("__version__", project["version"]),
    flags=re.IGNORECASE,
)

print(
    json.dumps(
        {
            "language": "python",
            "package": package,
            "distribution": project["name"],
            "version": version,
            "userAgent": versions["__user_agent__"],
            "generatorVersion": versions["__gen_version__"],
            "client": client,
            "services": services,
            "discovery": scan_models(),
            "requires": project["dependencies"],
            "extras": project.get("optional-dependencies", {}),
        }
    )
)
