"""Compare the types a Python editor sees in both installed SDKs.

Runtime signatures alone cannot detect an unresolved forward reference on
a lazy service. Generate identical consumer code for the two interpreters.
"""

import json
import subprocess
import sys
from pathlib import Path


def inferred(pyright, python, path, locations):
    run = subprocess.run(
        [pyright, "--pythonpath", python, "--pythonversion", "3.12", "--outputjson", path],
        stdout=subprocess.PIPE,
        text=True,
        check=False,
    )
    if not run.stdout or run.returncode:
        raise SystemExit(f"Pyright failed for {python} (exit {run.returncode})\n{run.stdout[:1200]}")
    results = {}
    for item in json.loads(run.stdout)["generalDiagnostics"]:
        assert item["severity"] == "information", item
        name = locations[item["range"]["start"]["line"]]
        message = item["message"]
        assert name in message, message
        assert not message.endswith(('"Unknown"', '"Any"')), message
        results[name] = message
    assert len(results) == len(locations), f"Missing inferred types for {python}"
    return results


def compare(pyright, candidate, names, size):
    # A single file referencing every Pydantic model exceeds Node's default
    # heap. Bound the number of types loaded by each Pyright invocation.
    path = Path("client_types.py")
    for start in range(0, len(names), size):
        lines = ["from typing import reveal_type", "from orq_ai_sdk import Orq, models"]
        locations = {}
        for i, name in enumerate(names[start : start + size]):
            if i % 35 == 0:
                lines.append(f"def check_{i}(sdk: Orq) -> None:")
            locations[len(lines)] = name
            lines.append(f"    reveal_type({name})")
        path.write_text("\n".join(lines) + "\n")
        expected = inferred(pyright, sys.executable, path, locations)
        actual = inferred(pyright, candidate, path, locations)
        for key, typ in expected.items():
            assert actual[key] == typ, f"{key}\n  published: {typ}\n  generated: {actual[key]}"


def main():
    pyright, candidate = sys.argv[1:]
    published = json.loads(Path("reference-python.json").read_text())
    methods = [name.replace("Orq.", "sdk.", 1) for name in published if name.startswith("Orq.")]
    models = [name for name in published if name.startswith("models.")]
    compare(pyright, candidate, methods, 180)
    compare(pyright, candidate, models, 540)
    print(f"Pyright · {len(methods)} methods and {len(models)} exported model types matched")


if __name__ == "__main__":
    main()
