// WebKit requires HTTPS even on localhost for __Host- session cookies.
import { readFileSync } from "node:fs";
import { request } from "node:http";
import { createServer } from "node:https";

createServer({ key: readFileSync("key.pem"), cert: readFileSync("cert.pem") }, (req, res) => {
  const upstream = request(
    { host: "127.0.0.1", port: process.env.PORT, path: req.url, headers: req.headers, method: req.method },
    (response) => {
      res.writeHead(response.statusCode, response.headers);
      response.pipe(res);
    },
  );
  upstream.on("error", () => {
    res.writeHead(503);
    res.end();
  });
  req.pipe(upstream);
}).listen(Number(process.env.E2E_PORT ?? 38764), "127.0.0.1");
