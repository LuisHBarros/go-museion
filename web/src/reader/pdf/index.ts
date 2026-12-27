import { GlobalWorkerOptions, getDocument, Util } from "pdfjs-dist";
import worker from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import { pdfAssets, renew } from "../../api/client";
import { tr } from "../../i18n";
import { copyButton, copyStyle } from "../copy";
import { el, type Mark, type Notify, numbered, type Pages, webLink } from "../pages";
import { findCode, type Run } from "./code";

GlobalWorkerOptions.workerSrc = worker;
export async function pdf(
  file: string,
  signal: AbortSignal,
  resize: () => void,
  goPage: (n: number) => void,
  notify: Notify,
): Promise<Pages> {
  const base = new URL(pdfAssets, location.href).href;
  const open = () =>
    getDocument({
      url: file,
      disableAutoFetch: true,
      disableStream: true,
      useWasm: false,
      cMapUrl: `${base}cmaps/`,
      cMapPacked: true,
      standardFontDataUrl: `${base}standard_fonts/`,
      wasmUrl: `${base}wasm/`,
    });
  let task = open();
  signal.addEventListener("abort", () => void task.destroy());
  let doc = await task.promise.catch(async (e) => {
    if (e.status !== 401) throw e;
    await renew();
    signal.throwIfAborted();
    task = open();
    return task.promise;
  });
  const ratios: number[] = [];
  const ratio = (n: number) => ratios[n] || ratios[0] || 0.72;
  const dimensions = numbered(doc.numPages, 1);
  async function render(n: number, width: number) {
    const page = await doc.getPage(n + 1).catch(async (e) => {
      if (e.status !== 401) throw e;
      await renew();
      signal.throwIfAborted();
      await task.destroy();
      task = open();
      doc = await task.promise;
      return doc.getPage(n + 1);
    });
    const natural = page.getViewport({ scale: 1 });
    if (!ratios[n]) {
      const estimate = ratio(n);
      ratios[n] = natural.width / natural.height;
      if (ratios[n] !== estimate) resize();
    }
    const scale = Math.min(width / natural.width, Math.sqrt(12e6 / (natural.width * natural.height)));
    const viewport = page.getViewport({ scale });
    const canvas = el("canvas");
    canvas.width = Math.ceil(viewport.width);
    canvas.height = Math.ceil(viewport.height);
    const [content, annotations] = await Promise.all([
      page.getTextContent(),
      page.getAnnotations({ intent: "display" }).catch(() => []),
      page.render({ canvas, viewport }).promise,
    ]);
    const image = await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error(tr("Unable to draw page"))))),
    );
    canvas.width = 0;
    page.cleanup();
    signal.throwIfAborted();
    return { url: URL.createObjectURL(image), content, natural, annotations };
  }
  type Render = Awaited<ReturnType<typeof render>>;
  const cache = new Map<number, { width: number; data: Promise<Render> }>();
  function drop(n: number) {
    cache.get(n)?.data.then(
      (page) => URL.revokeObjectURL(page.url),
      () => {},
    );
    cache.delete(n);
  }
  function get(n: number, width: number) {
    const prev = cache.get(n);
    if (prev && prev.width >= width) {
      cache.delete(n);
      cache.set(n, prev);
      return prev.data;
    }
    if (prev) drop(n);
    if (cache.size >= 6) drop(cache.keys().next().value ?? 0);
    const data = render(n, width);
    cache.set(n, { width, data });
    return data;
  }
  async function follow(destination: string | unknown[]) {
    const dest = typeof destination === "string" ? await doc.getDestination(destination) : destination;
    if (!dest?.length) return;
    const n = typeof dest[0] === "number" ? dest[0] : await doc.getPageIndex(dest[0]);
    if (!signal.aborted && Number.isInteger(n) && n >= 0 && n < doc.numPages) goPage(n);
  }
  function copyButtons({ natural, content }: Render, width: number) {
    const runs: Run[] = [];
    for (const item of content.items) {
      if (!("str" in item)) continue;
      const [a, b, c, d, x, y] = Util.transform(natural.transform, item.transform);
      const size = Math.hypot(c, d);
      // Only upright text: letters along a margin or a diagram are never code.
      if (a > 0 && Math.abs(b) < 0.01 * size)
        runs.push({ str: item.str, font: item.fontName, x, y, width: item.width, size });
    }
    const codes = findCode(runs, (font) => content.styles[font]?.fontFamily === "monospace");
    const buttons = codes.map((code) => {
      const button = copyButton(() => code.text, notify);
      // The layer is scaled with the page, the button keeps its size: beside the code if there is room.
      const scale = natural.width / width;
      const right = Math.min(natural.width, code.x + code.width + 44 * scale);
      button.style.cssText = `left:${right}px;top:${code.y}px;transform-origin:100% 0;transform:translateX(-100%) scale(${scale})`;
      return button;
    });
    return buttons.length ? [el("style", "", copyStyle), ...buttons] : [];
  }
  function layer(draw: Render, width: number, marks: Mark[], n: number) {
    const box = el("div", "layer");
    const { natural, content } = draw;
    box.style.transform = `scale(${width / natural.width})`;
    const measure = el("canvas").getContext("2d");
    const items = content.items.filter((item) => "str" in item);
    const text = items.map((item) => item.str).join("");
    const ranges = marks.flatMap((m, i) => {
      if (m.locator !== dimensions.locate(n) || !m.quote) return [];
      const start = text.indexOf(m.quote);
      return start < 0 ? [] : [{ start, end: start + m.quote.length, i }];
    });
    ranges.sort((a, b) => a.start - b.start);
    let offset = 0;
    for (const item of items) {
      const [a, b, c, d, x, y] = Util.transform(natural.transform, item.transform);
      const h = Math.hypot(c, d);
      const line = el("span", "line");
      if (measure) measure.font = `${h}px serif`;
      const length = measure?.measureText(item.str).width || 1;
      line.style.cssText =
        "left:" +
        x +
        "px;top:" +
        (y - h * 0.85) +
        "px;font-size:" +
        h +
        "px;line-height:1;transform:rotate(" +
        Math.atan2(b, a) +
        "rad) scaleX(" +
        item.width / length +
        ")";
      let pos = 0;
      for (const r of ranges) {
        const left = Math.max(pos, r.start - offset);
        const right = Math.min(item.str.length, r.end - offset);
        if (right <= left) continue;
        const span = el("span", "noted", item.str.slice(left, right));
        span.title = marks[r.i].note;
        span.tabIndex = 0;
        span.dataset.note = String(r.i);
        line.append(item.str.slice(pos, left), span);
        pos = right;
      }
      line.append(item.str.slice(pos));
      offset += item.str.length;
      box.append(line);
    }
    for (const annotation of draw.annotations) {
      if (annotation.subtype !== "Link" || !annotation.rect) continue;
      const link = el("a", "pdf-link");
      if (webLink(link, annotation.url || "")) {
        link.title = link.href;
      } else if (annotation.dest) {
        link.href = "#";
        link.title = tr("Go to linked page");
        link.onclick = (event) => {
          event.preventDefault();
          void follow(annotation.dest).catch(() => {});
        };
      } else continue;
      const [left, bottom, right, top] = annotation.rect;
      const [x1, y1] = natural.convertToViewportPoint(left, bottom);
      const [x2, y2] = natural.convertToViewportPoint(right, top);
      link.style.cssText = `position:absolute;left:${Math.min(x1, x2)}px;top:${Math.min(y1, y2)}px;width:${Math.abs(x2 - x1)}px;height:${Math.abs(y2 - y1)}px`;
      box.append(link);
    }
    box.append(...copyButtons(draw, width));
    return box;
  }
  return {
    ...dimensions,
    ratio,
    page(n, size, marks, zoom) {
      const box = el("div", "pg coming");
      box.dataset.pdf = String(n);
      box.dataset.n = String(n + 1);
      const expected = ratio(n);
      const width = size.h * expected;
      function show() {
        get(n, Math.ceil(width * devicePixelRatio * zoom))
          .then((draw) => {
            if (!box.isConnected) return;
            const img = new Image();
            img.src = draw.url;
            img.alt = `${tr("Page")} ${n + 1}`;
            box.replaceChildren(img);
            // The first render discovers the page dimensions and triggers a reflow.
            // Only expose clickable notes once that reflow has replaced the provisional page.
            if (expected === ratios[n] && !box.closest(".leaf")) {
              const words = layer(draw, width, marks, n);
              if (box.classList.contains("r")) words.style.left = "-100%";
              box.append(words);
            }
            box.classList.remove("coming");
          })
          .catch(() => {
            if (signal.aborted) return;
            const retry = el("button", "lost", tr("Try again"));
            retry.onclick = () => {
              drop(n);
              show();
            };
            box.replaceChildren(retry);
          });
      }
      show();
      return box;
    },
    preview(_, nearby, bounds) {
      const wanted = new Set(nearby);
      for (const n of cache.keys()) if (!wanted.has(n)) drop(n);
      for (const n of wanted) {
        if (cache.has(n)) continue;
        const width = Math.min(bounds.w, bounds.h * ratio(n));
        get(n, Math.ceil(width * devicePixelRatio)).catch(() => {});
      }
    },
    close() {
      for (const n of cache.keys()) drop(n);
    },
  };
}
