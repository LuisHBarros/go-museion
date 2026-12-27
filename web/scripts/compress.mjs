import { cpSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { brotliCompressSync, gzipSync } from "node:zlib";

const pdf = "node_modules/pdfjs-dist";
const { version } = JSON.parse(readFileSync(pdf + "/package.json", "utf8"));
for (const dir of ["standard_fonts", "cmaps", "wasm"]) {
  cpSync(pdf + "/" + dir, "dist/assets/pdfjs-" + version + "/" + dir, {
    recursive: true,
    filter: (path) =>
      dir !== "wasm" ||
      path.endsWith("/wasm") ||
      path.endsWith("_nowasm_fallback.js") ||
      path.includes("LICENSE"),
  });
}
for (const file of readdirSync("dist", { recursive: true })) {
  if (!/\.(html|css|m?js|svg|json)$/.test(file) || file.startsWith(".")) continue;
  const p = "dist/" + file,
    bytes = readFileSync(p);
  writeFileSync(p + ".br", brotliCompressSync(bytes));
  writeFileSync(p + ".gz", gzipSync(bytes, { level: 9 }));
}
