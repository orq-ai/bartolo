"""Generate an Orq RC in an empty working directory or fetch the published reference.

Generation only reads a pinned, older SDK and the incoming schema/config.
Only the comparison downloads the exact matching release.
"""

import argparse
import hashlib
import json
import re
import shutil
import subprocess
import sys
import tarfile
import time
import tomllib
import zipfile
from pathlib import Path

RC = Path("packages/orq-rc")
SCHEMA = "openapi-prerelease.yaml"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def release(root, language):
    config = (root / RC / ".speakeasy/gen.yaml").read_text()
    # Match the canonical language block written by the release pipeline.
    versions = re.findall(
        rf"^{language}:\n  version: ([0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+)$", config, re.MULTILINE
    )
    if len(versions) != 1:
        raise SystemExit("Expected one explicit RC version in packages/orq-rc/.speakeasy/gen.yaml")
    version = versions[0]
    return {
        "language": language,
        "node": version,
        "python": version.replace("-rc.", "rc"),
        "schema_sha256": digest(root / SCHEMA),
    }


def version_key(release):
    return tuple(map(int, re.findall(r"[0-9]+", release["node"])))


def package_info(root, language):
    if language == "python":
        return tomllib.loads((root / "pyproject.toml").read_text())["project"]
    return json.loads((root / "package.json").read_text())


def lock(language, schema, package, output):
    subprocess.run(
        ["./bartolo", "sdk", "lock", schema, "--language", language, "--from", package, "--output", output],
        check=True,
    )
    return json.loads((Path(output) / "contract.json").read_text())


def generate(args, target):
    language, baseline = args.language, args.baseline
    original = release(baseline, language)
    if version_key(original) >= version_key(target):
        raise SystemExit("The naming baseline must predate the RC under test")
    profile = lock(language, baseline / SCHEMA, baseline / RC, "previous")
    version = target["python" if language == "python" else "node"]
    if profile["version"] != original["python" if language == "python" else "node"]:
        raise SystemExit("The pinned contract and its RC release disagree")
    settings = {
        "lock": "profile",
        "version": version,
        "user_agent": profile["userAgent"].replace(f" {original['node']} ", f" {target['node']} "),
    }
    config = {"app_name": "orq", "sdk": {"languages": {language: settings}}}
    Path(".bartolo.json").write_text(json.dumps(config))
    shutil.copyfile(args.sdk / SCHEMA, SCHEMA)
    with (args.artifacts / "schema.diff").open("w") as report:
        subprocess.run(["./bartolo", "sdk", "diff", baseline / SCHEMA, SCHEMA], stdout=report, check=True)
    if "breaking:" in (args.artifacts / "schema.diff").read_text():
        print("::warning::Review breaking OpenAPI changes in schema.diff before any migration")
    # This profile is disposable. Even breaking revisions should get a
    # comparison when possible. Keep the diff, never promote the profile.
    subprocess.run(
        [
            "./bartolo",
            "sdk",
            "update-lock",
            baseline / SCHEMA,
            SCHEMA,
            "--language",
            language,
            "--lock",
            "previous",
            "--output",
            "profile",
            "--allow-breaking",
        ],
        check=True,
    )
    subprocess.run(
        ["./bartolo", "sdk", "generate", SCHEMA, "--language", language, "--output", "sdk"],
        env={"PATH": "/nonexistent"},
        check=True,
    )
    package = package_info(Path("sdk"), language)
    if package["version"] != version or package["name"] != package_info(args.sdk / RC, language)["name"]:
        raise SystemExit("Wrong generated package name or version")
    metadata = {**target, "baseline": original}
    (args.artifacts / "candidate.json").write_text(json.dumps(metadata, indent=2) + "\n")
    print(f"Generated {package['name']} {version} from {target['schema_sha256']}")


def download(language, target):
    # Wait only for registry propagation, never fall back to a tag or another RC.
    if language == "typescript":
        archive = Path(f"orq-ai-node-{target['node']}.tgz")
        command = [
            "npm",
            "pack",
            "--ignore-scripts",
            "--silent",
            "--registry=https://registry.npmjs.org",
            f"@orq-ai/node@{target['node']}",
        ]
    else:
        archive = Path(f"orq_ai_sdk-{target['python']}-py3-none-any.whl")
        command = [
            sys.executable,
            "-m",
            "pip",
            "--isolated",
            "download",
            "-q",
            "--no-deps",
            "--only-binary=:all:",
            "--index-url",
            "https://pypi.org/simple",
            f"orq-ai-sdk=={target['python']}",
        ]
    for delay in (0, 5, 15, 30, 60):
        time.sleep(delay)
        if subprocess.run(command, check=False).returncode == 0:
            return archive
    raise SystemExit(f"Could not download {archive.name} from its registry")


def reference(args, target):
    proof = json.loads((args.artifacts / "candidate.json").read_text())
    if any(proof.get(key) != value for key, value in target.items()):
        raise SystemExit("Candidate was generated for another language, RC or schema")
    if version_key(proof["baseline"]) >= version_key(target):
        raise SystemExit("Candidate was seeded from the RC under test or a newer release")
    archive = download(args.language, target)
    candidate = args.artifacts / archive.name
    published_sha = digest(archive)
    pinned = json.loads(Path(__file__).with_name("releases.json").read_text())["preview"]
    checksum_key = "npm_sha256" if args.language == "typescript" else "wheel_sha256"
    if target["node"] == pinned["node"] and published_sha != pinned[checksum_key]:
        raise SystemExit("Registry artifact changed since the pinned preview")
    print(f"Published {archive.name} sha256={published_sha}\nCandidate sha256={digest(candidate)}")
    if args.language == "typescript":
        with tarfile.open(archive) as tar:
            tar.extractall(filter="data")
        key = "ts"
    else:
        with zipfile.ZipFile(archive) as wheel:
            wheel.extractall("package/src")
        shutil.copyfile(args.sdk / RC / "pyproject.toml", "package/pyproject.toml")
        key = "py"
    # This second import is strictly for coverage and synthetic responses.
    # sdk lock checks the reference covers every operation in this schema.
    profile = lock(args.language, args.sdk / SCHEMA, "package", "reference-lock")
    if profile["version"] != target["python" if key == "py" else "node"]:
        raise SystemExit("Published source and expected package version disagree")
    methods = [m for service in profile["services"] for m in service["methods"]]
    codes = [
        code
        for method in methods
        for r in method[key]["results"]
        for code in (r["status"] if isinstance(r["status"], list) else [r["status"]])
    ]
    if not methods or not profile["models"]:
        raise SystemExit("Empty reference contract")
    counts = {
        **target,
        "registry": True,
        "methods": len(methods),
        "typed_errors": sum(not code.startswith("2") for code in codes),
        "wire": len(codes) + len(methods),  # Also exercise a default error per operation.
    }
    if key == "ts":
        counts["ts_types"] = len(profile["models"])
    Path("release.json").write_text(json.dumps(counts, indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("generate", "reference"))
    parser.add_argument("language", choices=("typescript", "python"))
    parser.add_argument("sdk", type=Path)
    parser.add_argument("artifacts", type=Path)
    parser.add_argument("--baseline", type=Path)
    args = parser.parse_args()
    target = release(args.sdk, args.language)
    if args.phase == "generate":
        if not args.baseline:
            parser.error("generate requires --baseline")
        generate(args, target)
    else:
        reference(args, target)


if __name__ == "__main__":
    main()
