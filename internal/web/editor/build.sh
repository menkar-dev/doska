#!/usr/bin/env bash
# Rebuilds ../web/static/vendor/codemirror.js and SHA256SUMS from entry.mjs and package-lock.json:
#   bash internal/web/editor/build.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$here"/{entry.mjs,package.json,package-lock.json} "$work"
cd "$work"
npm ci --ignore-scripts --no-audit --no-fund
# the licence of every package that got into the file goes into its head
node node_modules/esbuild/bin/esbuild entry.mjs --bundle --minify --format=iife --target=es2022 --charset=ascii \
	--legal-comments=none --metafile=meta.json --outfile=body.js
node --input-type=module - >out.js <<'JS'
import { readFileSync } from "node:fs";
const names = [...new Set(Object.keys(JSON.parse(readFileSync("meta.json")).inputs)
  .filter((f) => f.startsWith("node_modules/")).map((f) => f.match(/^node_modules\/((@[^/]+\/)?[^/]+)/)[1]))].sort();
const texts = new Map();
for (const n of names) {
  const p = JSON.parse(readFileSync(`node_modules/${n}/package.json`));
  if (p.license !== "MIT") throw new Error(`${n}: ${p.license}`);
  const text = readFileSync(`node_modules/${n}/LICENSE`, "utf8").replace(/\r/g, "").trim();
  texts.set(text, [...(texts.get(text) || []), `${n} ${p.version}`]);
}
process.stdout.write("/*! CodeMirror 6 and what it needs, built by internal/web/editor/build.sh\n\n"
  + [...texts].map(([t, n]) => n.join(", ") + "\n\n" + t).join("\n\n----\n\n") + "\n*/\n" + readFileSync("body.js", "utf8"));
JS
mkdir -p "$here/../web/static/vendor"
cp out.js "$here/../web/static/vendor/codemirror.js"
cd "$here"
sha256sum entry.mjs package.json package-lock.json ../web/static/vendor/codemirror.js | sed 's/ \*/  /' >SHA256SUMS
