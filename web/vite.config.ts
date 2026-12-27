import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import pdf from "pdfjs-dist/package.json" with { type: "json" };
import { defineConfig } from "vite";
export default defineConfig({
  plugins: [react(), tailwindcss()],
  define: { __PDF_ASSETS__: JSON.stringify("/assets/pdfjs-" + pdf.version + "/") },
  server: {
    proxy: { "^/(auth|setup|library|me|collections|admin|settings)(/|$|\\?)": "http://localhost:8000" },
  },
  build: { manifest: true, sourcemap: false },
});
