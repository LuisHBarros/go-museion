import { copyButton, copyStyle } from "../copy";
import { el, type Mark, type Notify, type Pages, type Size } from "../pages";
import { compare, fromCfi, parse, toCfi } from "./cfi";
import { type Block, hideOutside, measureBlocks } from "./chunk";
import { codeBlocks } from "./code";
import { bookColors } from "./colors";
import { readPackage } from "./package";

function underline(flow: HTMLElement, marks: Mark[]) {
  marks.forEach((m, i) => {
    if (!m.note) return;
    const range = fromCfi(flow, m.locator);
    if (!range || range.collapsed) return;
    const walker = document.createTreeWalker(flow, NodeFilter.SHOW_TEXT);
    const texts: Text[] = [];
    for (let t = walker.nextNode(); t; t = walker.nextNode())
      if (range.intersectsNode(t)) texts.push(t as Text);
    for (const text of texts.reverse()) {
      const start = text === range.startContainer ? range.startOffset : 0;
      const end = text === range.endContainer ? range.endOffset : text.length;
      if (start >= end) continue;
      const line = el("span", "noted");
      line.dataset.note = String(i);
      line.title = m.note;
      line.tabIndex = 0;
      const part = new Range();
      part.setStart(text, start);
      part.setEnd(text, end);
      part.surroundContents(line);
    }
  });
}
export async function epub(
  path: string,
  signal: AbortSignal,
  anchor: string,
  resize: () => void,
  goPage: (n: number) => void,
  notify: Notify,
  progress: { loaded(part: number): void; counted(part: number): void },
): Promise<Pages> {
  const { chapters, fixed, outline, fonts } = await readPackage(path, signal, progress.loaded);
  type Chapter = (typeof chapters)[number];
  const byFile = new Map(chapters.map((c) => [c.file, c]));
  const entries = outline.flatMap((entry) => {
    const chapter = byFile.get(entry.file);
    return chapter ? [{ ...entry, chapter, column: 0 }] : [];
  });
  const press = el("div");
  press.style.cssText = "position:fixed;top:0;left:0;visibility:hidden;overflow:hidden;pointer-events:none";
  press.inert = true;
  document.body.append(press);
  const measure = press.attachShadow({ mode: "open" });
  const chapter = (n: number) => chapters.findLast((c) => c.offset <= n) ?? chapters[0];
  const byId = new Map(chapters.map((c) => [c.id, c]));
  const locateChapter = (locator: string) => byId.get(parse(locator)?.[0].path.split("!")[0] || "");
  // Chapters whose pictures and fonts are loaded, so their measures are final.
  const ready = new Set<Chapter>();
  // What a page of a chapter can leave out. Only for chapters measured at the present size.
  const blocks = new Map<Chapter, Block[]>();
  // Where each listing is, by chapter: one place for every column it runs through.
  const codes = new Map<Chapter, { block: number; column: number; top: number; right: number }[]>();
  let size: Size,
    font = "",
    pad = 0,
    width = 0,
    height = 0,
    all = 0,
    idle = 0,
    revision = 0,
    counted = false;
  const color = bookColors();
  let publisher = { family: true, paper: "publisher" };
  function css(c: Chapter) {
    return el(
      "style",
      "",
      `
    :where(a[href]){color:${color("#8e0012", publisher.paper)};text-decoration:underline}
    :where(p){margin:0.6em 0}
    :where(figure){margin:1em 0;text-align:center}
    :where(figcaption){font-size:.88em}
    @scope (.book-body) {
      ${c.style.replace(/([;{])color:([^;}]+)/g, (_, prefix, value) => prefix + "color:" + color(value, publisher.paper))}
    }
    :host{display:block;overflow:hidden;color:var(--type);background:var(--sheet)}
    .window{position:absolute;inset:${pad}px;overflow:hidden}
    .flow{font:${font};column-fill:auto;column-gap:0;column-width:${width}px;width:${width}px;height:${height}px;overflow-wrap:anywhere;user-select:text;-webkit-user-select:text}
    .flow img{max-width:100%;max-height:${height}px;object-fit:contain;break-inside:avoid;cursor:zoom-in}
    .flow a img{cursor:pointer}
    .flow pre{white-space:pre-wrap}
    ${publisher.family ? "" : ".flow .book-body,.flow .book-body *:not(code,pre,kbd,samp){font-family:inherit!important}"}
    ${publisher.paper === "publisher" ? "" : ".flow .book-body,.flow .book-body *{background-color:transparent!important}.flow a[href]{text-decoration:underline!important}"}
    .noted{cursor:pointer;text-decoration:underline 2px #f2b93b;text-underline-offset:3px}
    ${copyStyle}
    .folio{position:absolute;bottom:2%;text-align:center;width:100%;font:13px system-ui;color:var(--soft)}
    ${fixed ? ".flow img{width:100%;height:100%}" : ""}
  `,
    );
  }
  // A picture has no height until it loads, and text changes its width with its font.
  async function load(c: Chapter) {
    await Promise.all(
      Array.from(
        c.flow.querySelectorAll("img"),
        (img) =>
          img.complete ||
          new Promise((resolve) => {
            img.addEventListener("load", resolve, { once: true });
            img.addEventListener("error", resolve, { once: true });
          }),
      ),
    );
    await Promise.allSettled(fonts.map((face) => face.load()));
    ready.add(c);
  }
  function offsets() {
    all = 0;
    for (const c of chapters) {
      c.offset = all;
      all += c.count;
    }
  }
  function column(range: Range) {
    const rect = range.getClientRects()[0];
    return rect ? Math.max(0, Math.floor((rect.left + 0.5) / width)) : 0;
  }
  function measureChapter(c: Chapter) {
    measure.replaceChildren(css(c), c.flow);
    c.count = fixed ? 1 : Math.max(1, Math.round(c.flow.scrollWidth / width));
    c.places = [];
    measureAnchors(c);
    measureText(c);
    measureCode(c);
    if (!fixed) blocks.set(c, measureBlocks(c.flow, width));
  }
  function measureCode(c: Chapter) {
    for (const node of c.flow.querySelectorAll("[data-copy-block]")) node.removeAttribute("data-copy-block");
    const places = codeBlocks(c.flow).flatMap((node, block) => {
      node.dataset.copyBlock = "";
      return Array.from(node.getClientRects(), (rect) => {
        const column = Math.max(0, Math.floor((rect.left + 0.5) / width));
        return { block, column, top: rect.top, right: Math.max(0, (column + 1) * width - rect.right) };
      });
    });
    codes.set(c, places);
  }
  function measureAnchors(c: Chapter) {
    const range = new Range();
    for (const entry of entries) {
      if (entry.chapter !== c || !entry.fragment) continue;
      const target = c.flow.querySelector(`[data-anchor="${CSS.escape(entry.fragment)}"]`);
      if (target) {
        range.selectNode(target);
        entry.column = Math.min(c.count - 1, column(range));
      }
    }
  }
  function firstOffset(range: Range, text: Text, page: number) {
    let lo = 0;
    let hi = text.length - 1;
    while (lo < hi) {
      const mid = Math.floor((lo + hi) / 2);
      range.setStart(text, mid);
      range.setEnd(text, mid + 1);
      if (column(range) < page) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  }
  function measureText(c: Chapter) {
    const walker = document.createTreeWalker(c.flow, NodeFilter.SHOW_TEXT);
    const range = new Range();
    for (let t = walker.nextNode() as Text | null; t; t = walker.nextNode() as Text | null) {
      if (!t.data.trim()) continue;
      const path = t.parentElement?.dataset.cfi;
      if (!path) continue;
      range.setStart(t, t.length - 1);
      range.setEnd(t, t.length);
      const end = column(range);
      while (c.places.length <= end && c.places.length < c.count) {
        const offset = firstOffset(range, t, c.places.length);
        c.places.push(`cfi:epubcfi(${path}:${offset})`);
      }
    }
  }
  function layout(dim: Size, face: string, currentLocation = anchor, options = publisher) {
    if (
      size?.w === dim.w &&
      size.h === dim.h &&
      font === face &&
      publisher.family === options.family &&
      publisher.paper === options.paper
    )
      return;
    publisher = options;
    size = dim;
    font = face;
    pad = fixed ? 0 : Math.round(Math.min(size.w * 0.055, size.h * 0.045));
    width = Math.max(1, dim.w - 2 * pad);
    height = Math.max(1, dim.h - 2 * pad);
    press.style.width = `${width}px`;
    press.style.height = `${height}px`;
    const version = ++revision;
    counted = false;
    blocks.clear();
    const current = locateChapter(currentLocation) ?? chapters[0];
    measureChapter(current);
    offsets();
    const pending = chapters.filter((c) => c !== current || !ready.has(c));
    const many = pending.length;
    async function advance() {
      if (pending[0] && !ready.has(pending[0])) await load(pending[0]);
      if (signal.aborted || version !== revision) return;
      const next = pending.shift();
      if (next) {
        try {
          measureChapter(next);
        } catch {
          // One bad chapter must not stop the count of the others.
          next.count = 1;
        }
        progress.counted(1 - pending.length / many);
        idle = window.setTimeout(advance, 0);
      } else {
        offsets();
        counted = true;
        resize();
      }
    }
    // With another font the pages would have to be counted again.
    async function begin() {
      if (!fixed && !document.fonts.check(font)) {
        await document.fonts.load(font).catch(() => {});
        if (signal.aborted || version !== revision) return;
        measureChapter(current);
        offsets();
        resize();
      }
      await advance();
    }
    idle = window.setTimeout(begin, 0);
  }
  function locate(n: number) {
    const c = chapter(n);
    return c.places[n - c.offset] ?? `cfi:epubcfi(${c.id}!/4)`;
  }
  function find(locator: string) {
    const c = locateChapter(locator);
    if (!c) return 0;
    const at = parse(locator)?.[0];
    if (!at) return c.offset;
    // Each page knows its first position, so a place is found without laying the chapter out.
    let lo = 0;
    let hi = c.places.length - 1;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      const first = parse(c.places[mid])?.[0];
      if (first && compare(first, at) <= 0) lo = mid;
      else hi = mid - 1;
    }
    return c.offset + lo;
  }
  function follow(event: MouseEvent) {
    const link =
      event.target instanceof Element && event.target.closest<HTMLAnchorElement>("a[data-chapter]");
    if (!link) return;
    event.preventDefault();
    const target = byId.get(link.dataset.chapter || "");
    if (!target) return;
    const fragment = link.dataset.fragment;
    const node = fragment && target.flow.querySelector(`[data-anchor="${CSS.escape(fragment)}"]`);
    if (!node || fixed) return goPage(target.offset);
    measure.replaceChildren(css(target), target.flow);
    const range = new Range();
    range.selectNode(node);
    goPage(target.offset + Math.min(target.count - 1, column(range)));
  }
  offsets();
  await load(locateChapter(anchor) ?? chapters[0]);
  return {
    get count() {
      return all;
    },
    get counted() {
      return counted;
    },
    layout,
    locate,
    find,
    text: !fixed,
    ratio: () => 0.72,
    percent: (n) => (n + 1) / all,
    get contents() {
      return entries.length
        ? entries.map((e) => ({ name: e.name, depth: e.depth, page: e.chapter.offset + e.column }))
        : chapters.map((c) => ({ name: c.name, page: c.offset, depth: 0 }));
    },
    select: toCfi,
    page(n, _, marks) {
      const c = chapter(n);
      const sheet = el("div", "pg words");
      const shadow = sheet.attachShadow({ mode: "open" });
      const flow = c.flow.cloneNode(true) as HTMLElement;
      const drawn = blocks.get(c);
      const start = drawn ? hideOutside(flow, drawn, n - c.offset) : 0;
      flow.style.transform = `translateX(${-(n - c.offset - start) * width}px)`;
      underline(flow, marks);
      flow.addEventListener("click", follow);
      const view = el("div", "window", flow);
      const listings = flow.querySelectorAll<HTMLElement>("[data-copy-block]");
      for (const { block, column, top, right } of codes.get(c) ?? []) {
        if (column !== n - c.offset) continue;
        // biome-ignore lint/performance/useDomNodeTextContent: only innerText keeps the lines of <br> and block elements.
        const button = copyButton(() => listings[block].innerText.replace(/^\n+/, "").trimEnd(), notify);
        button.style.cssText = `top:${top}px;right:${right}px`;
        view.append(button);
      }
      shadow.append(css(c), view);
      if (!fixed) shadow.append(el("div", "folio", String(n + 1)));
      return sheet;
    },
    close() {
      clearTimeout(idle);
      press.remove();
    },
  };
}
