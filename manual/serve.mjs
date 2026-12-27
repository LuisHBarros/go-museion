// Serves dist on localhost, to look at the manual before it is published.
import { createReadStream, readdirSync } from "node:fs";
import { createServer } from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dist = path.join(
  path.dirname(fileURLToPath(import.meta.url)),
  path.basename(process.env.OUT ?? "dist"),
);
const port = Number(process.env.PORT ?? 8080);
const types = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css",
  ".js": "text/javascript",
  ".json": "application/json",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".woff2": "font/woff2",
};

// The address is only looked up among the files that were built, never made into a path.
// The list is read each time, as a build may have changed it.
function find(address) {
  for (const entry of readdirSync(dist, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile()) continue;
    const file = path.join(entry.parentPath, entry.name);
    const served = `/${path.relative(dist, file).split(path.sep).join("/")}`;
    if (served === address || served === `${address}index.html`) return file;
  }
}
createServer((request, response) => {
  const file = find(request.url.split("?")[0]);
  if (!file) return response.writeHead(404).end("Not found");
  response.writeHead(200, { "Content-Type": types[path.extname(file)] ?? "application/octet-stream" });
  createReadStream(file).pipe(response);
}).listen(port, "127.0.0.1", () => console.log(`http://localhost:${port}`));
