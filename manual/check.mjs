// Fails if docs/reference/routes.md and api/openapi.yaml do not have the same routes, or if
// a chapter names one that does not exist. The tests keep openapi.yaml true to the server.
import { globSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (file) => readFileSync(path.join(root, file), "utf8");
// Served by the web app and the metrics listener, which the description leaves out.
const others = new Set(["GET /", "GET /app/", "GET /{file}", "GET /metrics"]);
// {id} and {book_id} are the same to a reader, and so is the number of an example.
const same = (route) =>
  route
    .split("?")[0]
    .replace(/\{(?!file)[^{}]+\}/g, "{}")
    .replace(/\/\d+(?=\/|$)/g, "/{}");

const described = new Set();
let at = "";
for (const line of read("api/openapi.yaml").split("\n")) {
  if (/^\S/.test(line)) at = "";
  const route = /^ {2}(\/\S*):/.exec(line);
  if (route) at = route[1];
  const method = /^ {4}(get|post|put|patch|delete|head):/.exec(line);
  if (at && method) described.add(same(`${method[1].toUpperCase()} ${at}`));
}
const listed = new Set();
// "GET, HEAD" is a GET, as every GET answers HEAD too. {resource} stands for each of the five.
const resources = ["authors", "genres", "publishers", "series", "books"];
for (const [, method, route] of read("docs/reference/routes.md").matchAll(
  /^\| *([A-Z]+)(?:, HEAD)? *\| *`([^`]+)`/gm,
)) {
  if (others.has(`${method} ${route}`)) continue;
  for (const resource of route.includes("{resource}") ? resources : [""])
    listed.add(same(`${method} ${route.replace("{resource}", resource)}`));
}

const problems = [];
if (!described.size || !listed.size)
  problems.push("no routes found: correct the patterns in manual/check.mjs");
for (const route of described.difference(listed)) problems.push(`docs/reference/routes.md lacks ${route}`);
for (const route of listed.difference(described))
  problems.push(`docs/reference/routes.md has ${route}, but api/openapi.yaml does not`);
for (const file of globSync(["manual/content/**/*.md", "docs/reference/*.md"], { cwd: root }))
  for (const [, route] of read(file).matchAll(/`((?:GET|POST|PUT|PATCH|DELETE) \/[^`\s]*)`/g))
    if (!described.has(same(route)) && !others.has(route)) problems.push(`${file}: no route ${route}`);

if (problems.length) {
  console.error(problems.join("\n"));
  process.exit(1);
}
console.log(`${described.size} routes agree`);
