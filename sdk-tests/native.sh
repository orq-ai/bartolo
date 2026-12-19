#!/usr/bin/env bash
# Build and exercise both language packages without a running API.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$repo"
go build -o "$work/bartolo" .
cd "$work"
npm install --no-audit --no-fund --ignore-scripts --silent --no-save typescript@5.9.3
"${PYTHON:-python3}" -m venv env
env/bin/python -m pip install -q --disable-pip-version-check --only-binary=:all: \
  httpx==0.28.1 "pydantic>=2.11,<3" "typing-extensions>=4.14,<5"
(
  cd "$repo"
  PATH="$work/node_modules/.bin:$work/env/bin:$PATH" go test -tags=integration -count=1 -run '^TestWebSDKConsumers$' ./internal/sdkgen
)
cat > .bartolo.json <<'JSON'
{
  "app_name": "demo",
  "sdk": {"client_name":"Demo","languages":{"typescript":{},"python":{}}}
}
JSON
./bartolo sdk generate "$repo/internal/sdkmodel/testdata/fixture.yaml"
./bartolo sdk generate "$repo/sdk-tests/options.yaml" --language typescript --client-name FormsClient --output sdk/forms
./bartolo sdk generate "$repo/sdk-tests/options.yaml" --language python --package forms_sdk --client-name FormsClient --output sdk/forms_py
cd sdk
cp "$repo/sdk-tests/native.ts" "$repo/sdk-tests/native.py" .
../node_modules/.bin/tsc -p typescript/tsconfig.json
../node_modules/.bin/tsc -p forms/tsconfig.json
../node_modules/.bin/tsc --strict --target ES2022 --module Node16 --skipLibCheck --noEmitOnError native.ts
node native.js
PYTHONPATH="$PWD/python/src:$PWD/forms_py/src" ../env/bin/python -Werror native.py
