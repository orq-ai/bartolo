"""Read the public surface of a Python SDK without importing the package."""

import ast
import json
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


def response(branch):
    status, content = map(value, branch.test.args[1:])
    last = branch.body[-1]
    result = {"status": status, "media": content}
    for node in ast.walk(branch):
        if isinstance(node, ast.Call) and expr(node.func) == "unmarshal_json_response":
            result["model"] = expr(node.args[0])
    if isinstance(last, ast.Raise):
        result["kind"] = "error" if "model" in result else "default"
        result["wrapper"] = expr(last.exc.func)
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
                result.update(kind="headers", wrapper=name)
            else:
                raise ValueError(f"Unknown response factory {name}")
        else:
            result["kind"] = {"": "empty", "None": "empty", "http_res": "raw", "http_res.text": "text"}[
                expr(call)
            ]
    else:
        raise ValueError("Unsupported response codec")
    return result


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
    binding = {
        "asyncReturns": expr(twin.returns),
        "decorators": [expr(d) for d in fn.decorator_list],
        "request": expr(call) or "None",
        "accept": value(accept.orelse if isinstance(accept, ast.IfExp) else accept),
        "override": isinstance(accept, ast.IfExp),
        "stream": "stream" in do and value(do["stream"]),
        "results": codecs,
        "tags": value(hook["tags"]),
    }
    if call and expr(call.func) == "cast":
        binding["request"] = (
            f"utils.unmarshal(request, {expr(call.args[0])}) if not isinstance(request, BaseModel) else request"
        )
    if "get_serialized_body" in request:
        codec = request["get_serialized_body"].body
        if expr(codec.func) != "utils.serialize_request_body":
            raise ValueError("Unknown request encoder")
        binding["body"] = [expr(a) for a in codec.args]
    if expr(fn.args) != expr(twin.args):
        raise ValueError(f"Different async arguments for {fn.name}")
    return {
        "name": fn.name,
        "parameters": expr(fn.args),
        "returns": expr(fn.returns),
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
    preamble = [
        expr(n)
        for n in tree.body
        if isinstance(n, (ast.Import, ast.ImportFrom, ast.If))
        or (isinstance(n, ast.ClassDef) and n is not cls)
    ]
    service = {
        "module": module,
        "group": group,
        "name": name,
        "preamble": "\n".join(preamble),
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
        if node.name == "__init__" and module == "sdk":
            service["constructor"] = expr(node.args)
        if node.name.startswith("_") or node.name == "dynamic_import":
            continue
        service["methods"].append(operation(node, async_methods[node.name + "_async"]))


(client,) = (n for n, (mod, _, _) in classes.items() if mod == "sdk")
walk(client, [])
if {s["name"] for s in services} != set(classes):
    raise ValueError("Unreachable SDK services")
print(
    json.dumps(
        {
            "language": "python",
            "package": package,
            "distribution": project["name"],
            "version": project["version"],
            "client": client,
            "services": services,
            "requires": project["dependencies"],
            "extras": project.get("optional-dependencies", {}),
        }
    )
)
