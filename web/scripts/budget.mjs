import { readFileSync, statSync } from "node:fs";

const manifest = JSON.parse(readFileSync("dist/.vite/manifest.json", "utf8"));
// Union static imports only. Dynamic imports belong to the next screen or format.
function loaded(...entries) {
  const files = new Set();
  function add(key) {
    const chunk = manifest[key];
    if (files.has(chunk.file)) return;
    files.add(chunk.file);
    for (const dependency of chunk.imports ?? []) add(dependency);
    for (const asset of [...(chunk.css ?? []), ...(chunk.assets ?? [])]) files.add(asset);
  }
  for (const entry of entries) add(entry);
  return files;
}
function check(name, files, pattern, limit) {
  let bytes = 0;
  for (const file of files)
    if (pattern.test(file)) bytes += statSync("dist/" + file + (file.endsWith(".woff2") ? "" : ".br")).size;
  console.log(name, bytes, "/", limit * 1024);
  if (!bytes || bytes > limit * 1024) process.exitCode = 1;
}
const js = /\.m?js$/;
check("Display font", ["belleza.woff2"], /\.woff2$/, 17);
for (const key of Object.keys(manifest)) {
  const intro = key === "src/intro/index.tsx";
  if (!intro && !key.startsWith("src/screens/")) continue;
  const files = intro ? loaded(key) : loaded(key, "src/screens/Shell.tsx");
  check(key, files, js, 125);
  check(key + " styles", files, /\.css$/, 15);
}
const reader = "src/reader/index.tsx";
check("Reader", loaded(reader).difference(loaded("index.html")), js, 25);
for (const [format, limit] of [
  ["epub", 40],
  ["pdf", 430],
]) {
  const files = loaded("src/reader/" + format + "/index.ts").difference(loaded(reader));
  check(format, files, js, limit);
}
