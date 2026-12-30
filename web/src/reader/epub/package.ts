import { request } from "../../api/client";
import { serverMessage, tr } from "../../i18n";
import { el, webLink } from "../pages";
import { clean, xml } from "./clean";

type Files = Record<string, Uint8Array<ArrayBuffer>>;
type Loaded = (part: number) => void;
async function download(path: string, signal: AbortSignal, loaded: Loaded) {
  const response = await request(path, { signal });
  const total = Number(response.headers.get("Content-Length"));
  // The length of a compressed answer is not that of the file.
  if (!response.body || !total || response.headers.has("Content-Encoding")) return response.arrayBuffer();
  let size = 0;
  const counter = new TransformStream<Uint8Array<ArrayBuffer>, Uint8Array<ArrayBuffer>>({
    transform(chunk, controller) {
      size += chunk.length;
      loaded(size / total);
      controller.enqueue(chunk);
    },
  });
  return new Response(response.body.pipeThrough(counter)).arrayBuffer();
}
async function unpack(path: string, signal: AbortSignal, loaded: Loaded) {
  const data = await download(path, signal, loaded);
  signal.throwIfAborted();
  const worker = new Worker(new URL("./unpack.worker.ts", import.meta.url), { type: "module" });
  try {
    return await new Promise<Files>((resolve, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      worker.onmessage = (e) =>
        typeof e.data === "string" ? reject(new Error(serverMessage(e.data))) : resolve(e.data);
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

type OutlineEntry = { file: string; name: string; fragment: string; depth: number };

function fragmentOf(href: string) {
  const hash = href.indexOf("#");
  return hash === -1 ? "" : decodeURIComponent(href.slice(hash + 1));
}

function readOutline(items: Element[], resolve: (item: Element) => string, decode: (name: string) => string) {
  const labels = new Map<string, string>();
  const outline: OutlineEntry[] = [];
  const toc =
    items.find((item) => item.getAttribute("properties")?.split(/\s+/).includes("nav")) ??
    items.find((item) => item.getAttribute("media-type") === "application/x-dtbncx+xml");
  if (!toc) return { labels, outline };
  const name = resolve(toc);
  const content = decode(name);
  if (!content) return { labels, outline };
  const source = xml(content);
  const nav =
    Array.from(source.querySelectorAll("nav")).find((node) => node.getAttribute("epub:type") === "toc") ??
    source.querySelector("nav") ??
    source;
  for (const tag of nav.querySelectorAll("a, navPoint > content")) {
    const href = tag.getAttribute("href") || tag.getAttribute("src") || "";
    const title =
      tag.localName === "a" ? tag.textContent : tag.parentElement?.querySelector("text")?.textContent;
    const file = relative(name, href);
    if (!title || !file) continue;
    if (!labels.has(file)) labels.set(file, title.trim());
    try {
      outline.push({ file, name: title.trim(), fragment: fragmentOf(href), depth: outlineDepth(tag) });
    } catch {
      // An invalid fragment cannot be used as a link target.
    }
  }
  return { labels, outline };
}
function outlineDepth(tag: Element) {
  let depth = -1;
  for (let node = tag.parentElement; node; node = node.parentElement)
    if (node.localName === "li" || node.localName === "navPoint") depth++;
  return Math.max(0, depth);
}

function connectLinks(flow: HTMLElement, name: string, ids: Map<string, string>) {
  for (const link of flow.querySelectorAll<HTMLAnchorElement>("a[data-ref]")) {
    const href = link.dataset.ref || "";
    delete link.dataset.ref;
    if (webLink(link, href)) continue;
    const target = ids.get(relative(name, href));
    if (!target) continue;
    try {
      link.dataset.fragment = fragmentOf(href);
    } catch {
      continue;
    }
    link.dataset.chapter = target;
    link.href = "#";
  }
}

function allowedDeclarations(declaration: CSSStyleDeclaration) {
  const properties: string[] = [];
  for (const key of [
    "color",
    "background-color",
    "font-size",
    "line-height",
    "vertical-align",
    "text-decoration-line",
    "margin-top",
    "margin-bottom",
    "margin-left",
    "margin-right",
    "padding-top",
    "padding-bottom",
    "padding-left",
    "padding-right",
    "border-color",
    "border-width",
    "border-style",
    "border-collapse",
    "list-style-type",
    "break-inside",
    "hyphens",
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
    const value = declaration.getPropertyValue(key);
    if (!value || !/^[a-z0-9.% #,()/-]+$/i.test(value) || /(?:url|var|attr)\(/i.test(value)) continue;
    if (key === "font-size" && /^(inherit|100%|1em)$/.test(value)) continue;
    const scaled = value
      .replace(/(?<![\d.])([\d.]+)rem\b/g, "$1em")
      .replace(/(?<![\d.])([\d.]+)px\b/g, (v, n) => (key === "font-size" ? Number(n) / 16 + "em" : v));
    properties.push(`${key}:${scaled}`);
  }
  return properties;
}

export async function readPackage(path: string, signal: AbortSignal, loaded: Loaded) {
  const files = await unpack(path, signal, loaded);
  const decode = (name: string) => new TextDecoder().decode(files[name]);
  const root =
    xml(decode("META-INF/container.xml")).querySelector("rootfile")?.getAttribute("full-path") || "";
  const opf = xml(decode(root));
  const spine = opf.querySelector("spine");
  if (!spine) throw new Error(tr("No reading order in this book."));
  const prefix = `/${2 * (Array.from(opf.documentElement.children).indexOf(spine) + 1)}`;
  const items = Array.from(opf.querySelectorAll("manifest > item"));
  const resolve = (entry: Element) => relative(root, entry.getAttribute("href") || "");
  const { labels, outline } = readOutline(items, resolve, decode);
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
    sheet.replaceSync(source.replace(/@import[^;]*(?:;|$)/gi, ""));
    let result = "";
    const aliases = new Map<string, string>();
    loadFonts(sheet, name, aliases);
    for (const rule of sheet.cssRules) {
      if (rule instanceof CSSStyleRule) result += chapterRule(rule, aliases);
    }
    return result;
  }

  function loadFonts(sheet: CSSStyleSheet, name: string, aliases: Map<string, string>) {
    for (const rule of sheet.cssRules)
      if (rule instanceof CSSFontFaceRule) {
        const family = rule.style.fontFamily.replace(/["']/g, "");
        const file = /url\(["']?([^"')]+)/.exec(rule.style.getPropertyValue("src"))?.[1];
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
  }

  function chapterRule(rule: CSSStyleRule, aliases: Map<string, string>) {
    const selector = rule.selectorText
      .replace(/\b(html|body)\b|:root/g, ".book-body")
      .replace(/#([\w-]+)/g, '[data-anchor="$1"]');
    if (!/^[\w.\s*,>+~="[\]-]+$/.test(selector)) return "";
    const properties = allowedDeclarations(rule.style);
    const alias = aliases.get(rule.style.fontFamily.replace(/["']/g, ""));
    const family = rule.style.fontFamily
      .split(",")
      .map((x) => x.trim())
      .find((x) => /^(serif|sans-serif|monospace|system-ui|cursive|fantasy)$/i.test(x));
    if (!alias && family) properties.push(`font-family:${family}`);
    if (alias) properties.push(`font-family:${alias}`);
    return properties.length ? `${selector}{${properties.join(";")}}` : "";
  }

  const css = new Map<string, string>();
  function linkedStyles(doc: Document, name: string) {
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
    return style;
  }
  function inlineStyles(doc: Document, name: string) {
    // Parse inline declarations before sanitization, then apply the same property allowlist.
    const inline = new Map<string, string>();
    for (const node of doc.querySelectorAll<HTMLElement>("body [style]")) {
      const declarations = node.style?.cssText;
      if (!declarations) continue;
      const cls = inline.get(declarations) ?? `book-inline-${inline.size}`;
      inline.set(declarations, cls);
      node.classList.add(cls);
    }
    if (!inline.size) return "";
    return styles(Array.from(inline, ([value, cls]) => `.${cls}{${value}}`).join(""), name);
  }
  const ids = new Map<string, string>();
  function readChapter(name: string, id: string) {
    const doc = xml(decode(name));
    const flow = el("div", "flow");
    const style = linkedStyles(doc, name) + inlineStyles(doc, name);
    const body = el(
      "div",
      "book-body",
      clean(doc, id, (href) => asset(relative(name, href))),
    );
    body.className += " " + (doc.querySelector("body")?.getAttribute("class") || "");
    const type = doc.querySelector<HTMLElement>("body")?.dataset?.type;
    if (type) body.dataset.type = type;
    flow.append(body);
    connectLinks(flow, name, ids);
    return { flow, style, title: doc.querySelector("h1,h2,title")?.textContent };
  }
  // The book is open by the time most chapters are read, so a broken one says so in its
  // place and the others can still be read.
  function brokenChapter(error: unknown) {
    const message = error instanceof Error ? error.message : tr("Could not read chapter.");
    return {
      flow: el("div", "flow", el("div", "book-body", el("p", "", message))),
      style: "",
      title: undefined,
    };
  }
  const chapters = Array.from(spine.children).map((ref, i) => {
    const item = items.find((x) => x.getAttribute("id") === ref.getAttribute("idref"));
    if (!item) throw new Error(tr("Missing chapter."));
    const name = resolve(item);
    const id = `${prefix}/${2 * (i + 1)}`;
    ids.set(name, id);
    // Parsing is slow in a long book, so each chapter waits until it is first needed.
    let content: ReturnType<typeof readChapter> | undefined;
    const open = () => {
      try {
        content ??= readChapter(name, id);
      } catch (error) {
        content = brokenChapter(error);
      }
      return content;
    };
    return {
      id,
      file: name,
      get name() {
        return labels.get(name) || open().title || `${tr("Chapter")} ${i + 1}`;
      },
      get flow() {
        return open().flow;
      },
      get style() {
        return open().style;
      },
      offset: 0,
      count: 1,
      places: [] as string[],
    };
  });
  if (!chapters.length) throw new Error(tr("This book has no chapters."));
  const fixed =
    opf.querySelector('meta[property="rendition:layout"]')?.textContent?.trim() === "pre-paginated";
  return { chapters, fixed, outline, fonts };
}
