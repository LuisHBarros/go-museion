import { request } from "../../api/client";
import { el } from "../pages";
import { clean, xml } from "./clean";

type Files = Record<string, Uint8Array<ArrayBuffer>>;
async function unpack(path: string, signal: AbortSignal) {
  const data = await (await request(path, { signal })).arrayBuffer();
  signal.throwIfAborted();
  const worker = new Worker(new URL("./unpack.worker.ts", import.meta.url), { type: "module" });
  try {
    return await new Promise<Files>((resolve, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      worker.onmessage = (e) => (typeof e.data === "string" ? reject(new Error(e.data)) : resolve(e.data));
      worker.onerror = (e) => reject(new Error(e.message));
      worker.postMessage(data, [data]);
    });
  } finally {
    worker.terminate();
  }
}
function relative(base: string, ref: string) {
  if (!ref || /^(?:[a-z]+:|\/\/)/i.test(ref)) return "";
  try {
    return decodeURIComponent(new URL(ref, `https://epub.invalid/${base}`).pathname.slice(1));
  } catch {
    return "";
  }
}
export async function readPackage(path: string, signal: AbortSignal) {
  const files = await unpack(path, signal);
  const decode = (name: string) => new TextDecoder().decode(files[name]);
  const root =
    xml(decode("META-INF/container.xml")).querySelector("rootfile")?.getAttribute("full-path") || "";
  const opf = xml(decode(root));
  const spine = opf.querySelector("spine");
  if (!spine) throw new Error("No reading order in this book.");
  const prefix = `/${2 * (Array.from(opf.documentElement.children).indexOf(spine) + 1)}`;
  const items = Array.from(opf.querySelectorAll("manifest > item"));
  const resolve = (entry: Element) => relative(root, entry.getAttribute("href") || "");
  const toc =
    items.find((item) => item.getAttribute("properties")?.split(/\s+/).includes("nav")) ||
    items.find((item) => item.getAttribute("media-type") === "application/x-dtbncx+xml");
  const labels = new Map<string, string>();
  if (toc) {
    const name = resolve(toc);
    if (files[name])
      for (const tag of xml(decode(name)).querySelectorAll("nav a, navPoint > content")) {
        const href = tag.getAttribute("href") || tag.getAttribute("src") || "";
        const title =
          tag.localName === "a" ? tag.textContent : tag.parentElement?.querySelector("text")?.textContent;
        const key = relative(name, href);
        if (title && !labels.has(key)) labels.set(key, title.trim());
      }
  }
  const urls = new Map<string, string>(),
    fonts: FontFace[] = [];
  function asset(file: string) {
    if (!file || !Object.hasOwn(files, file)) return;
    if (!urls.has(file)) urls.set(file, URL.createObjectURL(new Blob([files[file]])));
    return urls.get(file);
  }
  signal.addEventListener("abort", () => {
    for (const url of urls.values()) URL.revokeObjectURL(url);
    for (const font of fonts) document.fonts.delete(font);
  });
  // Parse rules without mounting the author's stylesheet. Only typographic properties
  // can cross into the chapter. URL values are resolved exclusively from the archive.
  function styles(source: string, name: string) {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(source.replace(/@import[^;]*;/gi, ""));
    let result = "";
    const aliases = new Map<string, string>();
    for (const rule of sheet.cssRules)
      if (rule instanceof CSSFontFaceRule) {
        const family = rule.style.fontFamily.replace(/["']/g, "");
        const file = rule.style.getPropertyValue("src").match(/url\(["']?([^"')]+)/)?.[1];
        const data = file && files[relative(name, file)];
        if (!data || !family) continue;
        const alias = aliases.get(family) || `book-${crypto.randomUUID()}`;
        const font = new FontFace(alias, data, {
          style: rule.style.fontStyle || "normal",
          weight: rule.style.fontWeight || "normal",
        });
        fonts.push(font);
        document.fonts.add(font);
        aliases.set(family, alias);
      }
    for (const rule of sheet.cssRules)
      if (rule instanceof CSSStyleRule) {
        const selector = rule.selectorText.replace(/\b(html|body)\b|:root/g, ".flow");
        if (!/^[\w.\s#,>+-]+$/.test(selector)) continue;
        const properties = [];
        for (const key of [
          "text-align",
          "text-indent",
          "font-style",
          "font-weight",
          "text-transform",
          "letter-spacing",
          "white-space",
          "break-before",
          "break-after",
        ]) {
          const value = rule.style.getPropertyValue(key);
          if (value && /^[a-z0-9. -]+$/i.test(value)) properties.push(`${key}:${value}`);
        }
        const alias = aliases.get(rule.style.fontFamily.replace(/["']/g, ""));
        if (alias) properties.push(`font-family:${alias}`);
        if (properties.length) result += `${selector}{${properties.join(";")}}`;
      }
    return result;
  }
  const css = new Map<string, string>();
  const chapters = Array.from(spine.children).map((ref, i) => {
    const item = items.find((x) => x.getAttribute("id") === ref.getAttribute("idref"));
    if (!item) throw new Error("Missing chapter.");
    const name = resolve(item);
    const id = `${prefix}/${2 * (i + 1)}`;
    const doc = xml(decode(name));
    const title = labels.get(name) || doc.querySelector("h1,h2,title")?.textContent || `Chapter ${i + 1}`;
    const flow = el("div", "flow");
    let style = "";
    for (const link of doc.querySelectorAll('link[rel="stylesheet"],style')) {
      const href = link.getAttribute("href");
      if (!href) style += styles(link.textContent || "", name);
      else {
        const file = relative(name, href);
        if (!css.has(file)) css.set(file, styles(decode(file), file));
        style += css.get(file);
      }
    }
    flow.append(clean(doc, id, (href) => asset(relative(name, href))));
    return { id, name: title, flow, style, offset: 0, count: 1, places: [] as string[] };
  });
  if (!chapters.length) throw new Error("This book has no chapters.");
  const fixed =
    opf.querySelector('meta[property="rendition:layout"]')?.textContent?.trim() === "pre-paginated";
  return { chapters, fixed };
}
