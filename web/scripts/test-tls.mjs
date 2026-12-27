// WebKit requires HTTPS even on localhost for __Host- session cookies.
import { readFileSync } from "node:fs";
import { request } from "node:http";
import { createServer } from "node:https";

const loopback = "127.0.0.1";
const upstreamPort = Number(process.env.PORT);
const requestHeaders = [
  "accept",
  "accept-encoding",
  "authorization",
  "content-length",
  "content-type",
  "cookie",
  "if-modified-since",
  "if-none-match",
  "if-range",
  "origin",
  "range",
  "x-museion-client",
];
const responseHeaders = [
  "accept-ranges",
  "cache-control",
  "content-disposition",
  "content-encoding",
  "content-length",
  "content-range",
  "content-security-policy",
  "content-type",
  "etag",
  "last-modified",
  "referrer-policy",
  "retry-after",
  "set-cookie",
  "vary",
  "x-content-type-options",
  "x-frame-options",
];

function localPath(value) {
  if (typeof value !== "string" || !value.startsWith("/") || value.startsWith("//") || value.includes("\\"))
    return;
  const base = "http://127.0.0.1";
  const url = new URL(value, base);
  if (url.origin !== base || url.pathname.startsWith("//")) return;
  return url.pathname + url.search;
}

function forwardResponse(response, downstream) {
  downstream.statusCode = response.statusCode ?? 502;
  for (const name of responseHeaders) {
    const value = response.headers[name];
    if (value !== undefined) downstream.setHeader(name, value);
  }
  const location = localPath(response.headers.location);
  if (location) downstream.setHeader("location", location); // NOSONAR: localPath keeps only paths on this origin.
  response.on("error", (error) => downstream.destroy(error));
  response.pipe(downstream);
}

createServer({ key: readFileSync("key.pem"), cert: readFileSync("cert.pem") }, (req, res) => {
  const path = localPath(req.url);
  if (!path || req.method === "CONNECT") {
    res.writeHead(400).end();
    return;
  }
  // The host and the port are fixed: the client chooses only the path.
  const target = { hostname: loopback, port: upstreamPort, path, method: req.method };
  const upstream = request(target, (response) => forwardResponse(response, res)); // NOSONAR: not SSRF.
  for (const name of requestHeaders) {
    const value = req.headers[name];
    if (value !== undefined) upstream.setHeader(name, value);
  }
  upstream.on("error", () => {
    if (res.headersSent) res.destroy();
    else res.writeHead(503).end();
  });
  res.on("close", () => {
    if (!res.writableFinished) upstream.destroy();
  });
  req.pipe(upstream);
}).listen(Number(process.env.E2E_PORT ?? 38764), loopback);
