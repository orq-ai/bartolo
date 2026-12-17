"""Locate public names in the OpenAPI graph during a one-time migration.

The AST inventories are temporary. Persist only the names used to present
each schema and its fields, never definitions, validators or implementations.
"""

import json
import re
import sys
from collections import defaultdict


def key(name):
    return re.sub("[^a-z0-9]", "", name.lower())


def qualify(name, area):
    return name if not area or "." in name else area + "." + name


def simplify(expr):
    if isinstance(expr, list) and expr[0] == "or":
        parts = [x for x in expr[1:] if x not in ("null", "undefined")]
        return parts[0] if len(parts) == 1 else ["or", *parts]
    return expr


def name_of(expr, area):
    expr = simplify(expr)
    if not isinstance(expr, list):
        return ""
    if expr[0] in ("Array", "map", "tag", "EventStream"):
        return name_of(expr[1], area)
    return qualify(expr[0], area) if len(expr) == 1 else ""


class Names:
    def __init__(self, data):
        self.types = data["types"]
        self.ops = data["ops"]
        self.decls = data["discovery"]
        self.services = data["services"]
        self.used = set()
        self.inline = defaultdict(list)

    def lookup(self, ref):
        return self.types.get(ref.get("ref"), ref)

    def visit(self, ref, expr, area, owner, stream=False):
        if not ref or not expr:
            return ""
        expr = simplify(expr)
        if not isinstance(expr, list):
            return ""
        if expr[0] in ("map", "Array") and "item" in ref:
            return self.visit(ref["item"], expr[1], area, owner)
        node = self.lookup(ref)
        if expr[0] == "or":
            if node["k"] == "union":
                self.inline[owner, repr(expr)].append((node, self.union(node, expr, area, owner)))
            elif node.get("format") == "binary":
                name = name_of(expr[1], area)
                if name in self.decls:
                    self.decls[name]["role"] = "file"
                    return name
            return ""
        name = name_of(expr, area)
        d = self.decls.get(name)
        if d is None:
            return ""
        value = d["type"]
        area, owner = d["area"], d["file"]
        if (
            isinstance(value, list)
            and value[0] == "or"
            and any(isinstance(a, list) and a[0] in ("EventStream", "ReadableStream") for a in value[1:])
        ):
            d["role"] = "media"
            d["cases"] = [
                {"index": i, "ref": name_of(a, area), "tag": a[0] if len(a) > 1 else ""}
                for i, a in enumerate(value[1:])
            ]
            branch = value[2][1] if stream else value[1]
            self.visit(ref, branch, area, owner)
            return name
        if not ref.get("ref") or name in self.used:
            return name
        self.used.add(name)
        d["origin"] = node["origin"]
        if value == "class":
            d["role"] = "error"
            d["target"] = self.visit(ref, [name + "Data"], area, owner)
        elif isinstance(value, dict):
            if (
                "headers" in value
                and "result" in value
                and not any(f["key"] == "headers" for f in node.get("fields", []))
            ):
                d["role"] = "headers"
                d["target"] = self.visit(ref, value["result"][1], area, owner)
            else:
                self.fields(name, node)
        elif value[0] == "or":
            if node["k"] != "union":
                raise ValueError(f"{name} expected union at {node['origin']} ({node['k']})")
            d["cases"] = self.union(node, value, area, owner)
        elif value[0] != "ClosedEnum":
            d["role"] = "alias"
            d["target"] = self.visit(ref, value, area, owner)
        return name

    def fields(self, name, node):
        d = self.decls[name]
        props = d["type"]
        by_wire = {key(f["alias"] or f["key"]): f for f in node["fields"]}
        labels = {}
        for public, (_, expr) in props.items():
            alias = d.get("aliases", {}).get(public, public)
            field = by_wire.get(key(public)) or by_wire.get(key(alias))
            if not field and "requestbody" in by_wire:
                field = by_wire["requestbody"]
            if not field:
                if public in ("*", "additionalProperties", "additional_properties"):
                    if node.get("extra"):
                        self.visit(node["extra"], expr[1], d["area"], d["file"])
                    continue
                raise ValueError(f"{name}.{public} has no matching property at {node['origin']}")
            ref = self.visit(field["type"], expr, d["area"], d["file"])
            label = {}
            if public != field["key"] or "_" in public or any(c.isupper() for c in public):
                label["name"] = public
            if public in d.get("aliases", {}):
                label["alias"] = alias
            if ref:
                label["ref"] = ref
            if label:
                labels[field["key"]] = label
        if not d["area"]:
            present = {key(f) for f in props}
            for field in node["fields"]:
                if key(field["alias"] or field["key"]) not in present:
                    if field.get("read"):
                        d["out"] = True
                    if field.get("write"):
                        d["in"] = True
        if labels:
            d["fields"] = labels

    def flatten(self, node):
        for ref in node["anyOf"]:
            child = self.lookup(ref)
            if child["k"] == "union" and child["origin"].startswith(node["origin"] + "/"):
                yield from self.flatten(child)
            else:
                yield ref

    def score(self, ref, expr, area):
        """Match reordered branches by discriminator, field names and requiredness."""
        node = self.lookup(ref)
        if isinstance(expr, list) and expr[0] in ("map", "Array"):
            if node["k"] != expr[0].lower():
                return -1000
            return 50 + self.score(node["item"], expr[1], area)
        name = name_of(expr, area)
        d = self.decls.get(name)
        if d and isinstance(d["type"], dict):
            if node["k"] != "object":
                return -1000
            props = {key(k): v for k, v in d["type"].items()}
            fields = {key(f["alias"] or f["key"]): f for f in node["fields"]}
            score = 50 - 4 * len(fields.keys() ^ props.keys())
            for k in props.keys() & fields.keys():
                optional, prop = props[k]
                if optional == fields[k]["required"]:
                    score -= 1
                t = self.lookup(fields[k]["type"])
                if t["k"] == "enum":
                    enum = self.decls.get(name_of(prop, d["area"]), {})
                    if list(enum.get("members", {})) == t["enum"] or simplify(prop) == json.dumps(
                        t["enum"][0]
                    ):
                        score += 20
            return score + 5 * (key(d["name"]) == key(ref.get("ref", "")))
        if d and isinstance(d["type"], list) and d["type"][0] == "or":
            return 60 if node["k"] == "union" else -100
        if d and "members" in d:
            return 60 if node.get("enum") == list(d["members"]) else -100
        if isinstance(expr, list):
            return 30 if node["k"] == expr[0].lower() else -30
        if node["k"] == "enum" and json.dumps(node["enum"][0]) == expr:
            return 60
        return 30 if node["k"] == expr or (node["k"] == "integer" and expr == "number") else 0

    def union(self, node, expr, area, owner):
        variants = dict(enumerate(self.flatten(node) if area else node["anyOf"]))
        cases = []
        for value in expr[1:]:
            if not variants:
                raise ValueError(f"unmatched union at {node['origin']}")
            index = max(variants, key=lambda i: self.score(variants[i], value, area))
            ref = variants.pop(index)
            entry = {"index": index}
            name = self.visit(ref, value, area, owner)
            if name:
                entry["ref"] = name
            if isinstance(value, list) and value[0] == "tag":
                entry["tag"] = value[2]
            cases.append(entry)
        if not area:
            return cases
        # A nested union may be flattened in a field but have its own public name.
        for r in node["anyOf"]:
            t = self.lookup(r)
            if t["k"] != "union" or not t["origin"].startswith(node["origin"] + "/"):
                continue
            subset = list(self.flatten(t))
            flat = list(self.flatten(node))
            subexpr = ["or"] + [v for a, v in zip(cases, expr[1:]) if flat[a["index"]] in subset]
            if len(subexpr) > 1:
                self.inline[owner, repr(subexpr)].append((t, self.union(t, subexpr, area, owner)))
        return cases

    def ts_roots(self, method, op):
        ts = method["ts"]
        if ts.get("request"):
            ref = op["request"]
            self.visit(ref.get("item", ref), [ts["request"]], "operations", "")
        for response in ts["results"]:
            if response.get("model"):
                ref = op["resp"][response["status"] + " " + response["media"]]
                self.visit(
                    ref.get("item", ref),
                    [response["model"]],
                    "operations",
                    "",
                    response["media"] == "text/event-stream",
                )

    def py_roots(self, method, op):
        py = method["py"]
        if op.get("request"):
            ref = op["request"]
            self.visit(ref.get("item", ref), [py["request"]], "", "")
        for response in py["results"]:
            name = response.get("wrapper") or response.get("model", "")
            if not name or response["kind"] == "default":
                continue
            status = response["status"]
            if isinstance(status, list):
                status = status[0]
            ref = op["resp"][str(status) + " " + response["media"]]
            self.visit(ref.get("item", ref), [name], "", "")

    def bind(self):
        for service in self.services:
            for m in service["methods"]:
                op = self.ops[m["verb"] + " " + m["route"]]
                if "ts" in m:
                    self.ts_roots(m, op)
                else:
                    self.py_roots(m, op)
        for name, d in self.decls.items():
            if name in self.used or "role" in d:
                continue
            value = d["type"]
            if d["name"] == "Security":
                sec = next(k for k in self.types if k.startswith("security:"))
                self.visit({"ref": sec}, [name], d["area"], d["file"])
            elif value == "class":
                d["role"] = "runtime"
            elif isinstance(value, list) and value[0] == "or":
                choices = self.inline[d["file"], repr(value)]
                if not choices:
                    raise ValueError("no union for " + name)
                node, cases = choices.pop(0)
                d["origin"], d["cases"] = node["origin"], cases
            elif isinstance(value, list) and len(value) == 1:
                d["role"] = "alias"
                d["target"] = name_of(value, d["area"])
            elif d["name"] in self.types:
                self.visit({"ref": d["name"]}, [name], d["area"], d["file"])
            else:
                raise ValueError("no matching schema for " + name)
        for d in self.decls.values():
            del d["type"]
            d.pop("aliases", None)
            if not d["area"]:
                d.pop("members", None)
        return list(self.decls.values())


if __name__ == "__main__":
    json.dump(Names(json.load(sys.stdin)).bind(), sys.stdout)
