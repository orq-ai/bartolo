#!/usr/bin/env bash
# Install the released SDKs and their replacements in disjoint directories.
# Only package installation and the checksum-pinned inputs use the network.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$repo"
go build -o "$work/bartolo" .
cd "$work"
unset PYTHONPATH PYTHONOPTIMIZE NODE_PATH ORQ_API_KEY ORQ_MANAGEMENT_KEY
export PYTHONDONTWRITEBYTECODE=1 PIP_DISABLE_PIP_VERSION_CHECK=1
python=${PYTHON:-python3}
"$python" -m venv published/python
"$python" -m venv candidate/python
mkdir -p source/src consumer
# Use the requested interpreter for the one-time AST import as well.
export PATH="$work/published/python/bin:$PATH"

version=4.19.18
node_sha=c24adb75e7cb002fe9b266ccc567871b7d9e4c5a
python_sha=49e435e7b35561d5a182942ffdbd0daefad1a62a
curl --fail --silent --show-error --location --retry 3 \
  "https://raw.githubusercontent.com/orq-ai/orq-node/$node_sha/openapi.yaml" -o openapi.yaml
curl --fail --silent --show-error --location --retry 3 \
  "https://raw.githubusercontent.com/orq-ai/orq-python/$python_sha/pyproject.toml" -o source/pyproject.toml
npm pack --silent --ignore-scripts "@orq-ai/node@$version"
python3 -m pip download -q --no-deps --only-binary=:all: "orq-ai-sdk==$version"
shasum -a 256 -c <<'HASHES'
e4b92f12f34040022ec97f585398b0b945e5b81f2fafe6cf43a4ec062c30daed  openapi.yaml
ff1bc7df68d13cd04b11c0dc4cb4f4cf22af43edfa24f04fe70aadf4e63e8d6c  source/pyproject.toml
19a67b0931d5a36eca7f14f5dc8fb2b6942c173aed50f90495ae9b952f075850  orq_ai_sdk-4.19.18-py3-none-any.whl
9bc034c36873bcef738ad0848496d281bb912dc14f83f4cf046c64591781b160  orq-ai-node-4.19.18.tgz
HASHES

npm_args=(--ignore-scripts --no-audit --no-fund --silent --no-save --no-package-lock)
node_deps=(typescript@5.9.3 zod@3.25.76 @types/node@22.20.8)
npm install --prefix published "${npm_args[@]}" "${node_deps[@]}" "$work/orq-ai-node-$version.tgz"
wheel="orq_ai_sdk-$version-py3-none-any.whl"
python3 -m pip install -q --only-binary=:all: "$wheel"
python3 -m pip freeze --exclude orq-ai-sdk > constraints.txt
python3 -m zipfile -e "$wheel" source/src
reference="$work/published/node_modules/@orq-ai/node"
# Exercise the full release document without any imported bindings as well.
mkdir native
(
  cd native
  ../bartolo init orq-ai --sdk-languages typescript,python
  ../bartolo generate ../openapi.yaml
  ../bartolo sync
  test ! -e go.mod && test ! -e sdk/go
  ../published/node_modules/.bin/tsc -p sdk/typescript/tsconfig.json --noEmitOnError
  PYTHONPATH="$PWD/sdk/python/src" python3 -Werror "$repo/sdk-tests/native_types.py"
)
NODE_PATH="$work/published/node_modules" ./bartolo sdk lock openapi.yaml \
  --language typescript --from "$reference" --output locks/typescript
./bartolo sdk lock openapi.yaml --language python --from source --output locks/python
cat > .bartolo.json <<'JSON'
{
  "app_name": "orq",
  "sdk": {"languages": {
    "typescript": {"lock": "locks/typescript"},
    "python": {"lock": "locks/python"}
  }}
}
JSON
./bartolo sdk generate openapi.yaml
./bartolo sdk generate openapi.yaml
(
  cd sdk/typescript
  npm install "${npm_args[@]}" "${node_deps[@]}"
  npm run build --silent -- --noEmitOnError
  npm pack --ignore-scripts --silent --pack-destination "$work/candidate"
)
npm install --prefix consumer "${npm_args[@]}" "${node_deps[@]}" "$work/candidate/orq-ai-node-$version.tgz"
candidate/python/bin/python -m pip wheel --no-deps --wheel-dir candidate -q sdk/python
candidate/python/bin/python -m pip install -q --only-binary=:all: -c constraints.txt "candidate/$wheel"

for dir in published consumer; do
  (
    cd "$dir"
    cp "$repo"/sdk-tests/{consumer.ts,consumer.py,loopback.py} .
    node_modules/.bin/tsc --strict --target ES2022 --module Node16 --skipLibCheck --noEmitOnError consumer.ts
    node_modules/.bin/tsc --strict --target ES2022 --module commonjs --moduleResolution node --skipLibCheck --noEmit consumer.ts
    if [[ $dir == published ]]; then
      python/bin/python loopback.py
    else
      ../candidate/python/bin/python loopback.py
    fi
  )
done

cp "$repo"/sdk-tests/{typescript.cjs,node_requests.cjs,python_surface.py,python_requests.py} consumer/
cd consumer
# Do not let TypeScript merge identically versioned packages by package ID.
mkdir reference
(cd "$reference" && find . -name '*.d.ts' -print0 | tar --null -cf - -T -) | tar -xf - -C reference
target="$PWD/node_modules/@orq-ai/node/dist"
node typescript.cjs "$PWD/reference" "$target"
node_modules/.bin/tsc --strict --target ES2022 --module Node16 --skipLibCheck --noEmit contract.ts
node node_requests.cjs "$work/locks/typescript/contract.json" "$reference" "$target"
python3 python_surface.py --capture
../candidate/python/bin/python python_surface.py
for env in published candidate; do
  "../$env/python/bin/python" python_requests.py reference-python.json "$env.json" "$work/locks/python/contract.json"
done
diff -u published.json candidate.json
echo "Public declarations and mocked requests match the installed $version packages."

# Keep the release comparison independent of the schema extension. Exercise
# new methods on existing classes, a nested group and a new root group.
cd "$work"
python3 "$repo/sdk-tests/extend_schema.py"
./bartolo sdk generate extended.yaml
cd sdk
cp "$repo"/sdk-tests/additions.{py,ts} .
typescript/node_modules/.bin/tsc -p typescript/tsconfig.json --noEmitOnError
typescript/node_modules/.bin/tsc --strict --target ES2022 --module Node16 --skipLibCheck --noEmitOnError additions.ts
node additions.js
PYTHONPATH="$PWD/python/src" ../candidate/python/bin/python additions.py
echo "Added four operations using the same clients, credentials and transports."
