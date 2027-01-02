import { GlobalWorkerOptions, getDocument, Util } from "pdfjs-dist";
import worker from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import { pdfAssets, renew } from "../../api/client";
import { tr } from "../../i18n";
import { copyButton, copyStyle } from "../copy";
import { type Contents, el, type Mark, type Notify, numbered, type Pages, webLink } from "../pages";
import { findCode, type Run } from "./code";

GlobalWorkerOptions.workerSrc = worker;

// Takes the pixels out of the canvas and gives its memory back.
async function blobOf(canvas: HTMLCanvasElement) {
  const image = await new Promise<Blob>((resolve, reject) =>
    canvas.toBlob((b) => (b ? resolve(b) : reject(new Error(tr("Unable to draw page"))))),
  );
  canvas.width = 0;
  return image;
}

// A scanned page is one picture of its text, so it has to change with the paper.
// A cover is one picture too, but not mostly white.
function scanned(canvas: HTMLCanvasElement) {
  const small = el("canvas");
  small.width = small.height = 32;
  const ctx = small.getContext("2d");
  if (!ctx) return false;
  ctx.drawImage(canvas, 0, 0, 32, 32);
  const { data } = ctx.getImageData(0, 0, 32, 32);
  let light = 0;
  for (let i = 0; i < data.length; i += 4) if (Math.min(data[i], data[i + 1], data[i + 2]) > 170) light++;
  return light > 32 * 32 * 0.6;
}

type Area = { left: number; top: number; right: number; bottom: number };

// The places of the pictures, as parts of the page. pdf.js gives three corners of each.
function picturesOf(corners: ArrayLike<number>, canvas: HTMLCanvasElement) {
  const areas: Area[] = [];
  for (let i = 0; i < corners.length; i += 6) {
    const [x1, y1, x2, y2, x3, y3] = Array.from({ length: 6 }, (_, k) => corners[i + k]);
    const xs = [x1, x2, x3, x2 + x3 - x1];
    const ys = [y1, y2, y3, y2 + y3 - y1];
    const area = {
      left: Math.max(0, Math.min(...xs)),
      top: Math.max(0, Math.min(...ys)),
      right: Math.min(1, Math.max(...xs)),
      bottom: Math.min(1, Math.max(...ys)),
    };
    if ((area.right - area.left) * (area.bottom - area.top) > 0.8 && scanned(canvas)) return [];
    areas.push(area);
  }
  return areas;
}

// A picture can be saved in slices, or with its shadow as one more. What touches is one picture.
function joined(pictures: Area[]) {
  const near = 0.004;
  const whole: Area[] = [];
  for (let next of pictures) {
    for (let i = whole.length - 1; i >= 0; i--) {
      const other = whole[i];
      if (
        next.left > other.right + near ||
        next.right < other.left - near ||
        next.top > other.bottom + near ||
        next.bottom < other.top - near
      )
        continue;
      next = {
        left: Math.min(next.left, other.left),
        top: Math.min(next.top, other.top),
        right: Math.max(next.right, other.right),
        bottom: Math.max(next.bottom, other.bottom),
      };
      whole.splice(i, 1);
      i = whole.length;
    }
    whole.push(next);
  }
  return whole;
}

// One clip-path with all the pictures, for a drawing of this part of the page.
function clip(pictures: Area[], part: Area = { left: 0, top: 0, right: 1, bottom: 1 }) {
  const x = (at: number) => `${(((at - part.left) / (part.right - part.left)) * 100).toFixed(3)}%`;
  const y = (at: number) => `${(((at - part.top) / (part.bottom - part.top)) * 100).toFixed(3)}%`;
  // Back to the same corner after each, so that the lines between them hold no area.
  const points = pictures.flatMap((p) => {
    const [l, t, r, b] = [x(p.left), y(p.top), x(p.right), y(p.bottom)];
    return ["0 0", `${l} ${t}`, `${r} ${t}`, `${r} ${b}`, `${l} ${b}`, `${l} ${t}`];
  });
  return `polygon(${points.join()})`;
}

// Bookmarks can jump backward. Compute exclusive ends in page order without
// changing the outline, and leave chapters sharing a start page unmetered.
function chapterRanges(entries: Contents, count: number) {
  const chapters = entries.filter((entry) => !entry.depth).sort((a, b) => a.page - b.page);
  for (const [i, chapter] of chapters.entries()) {
    if (chapters[i - 1]?.page === chapter.page || chapters[i + 1]?.page === chapter.page) continue;
    chapter.stop = chapters[i + 1]?.page ?? count;
  }
}

export async function pdf(
  file: string,
  signal: AbortSignal,
  resize: () => void,
  goPage: (n: number) => void,
  notify: Notify,
  settled: (rect: DOMRect) => DOMRect,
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
  // Pages and the outline can find the session expired together: they share one new document.
  let reopening: Promise<void> | undefined;
  function reopen() {
    reopening ??= (async () => {
      await renew();
      signal.throwIfAborted();
      await task.destroy();
      task = open();
      doc = await task.promise;
    })().finally(() => {
      reopening = undefined;
    });
    return reopening;
  }
  // Whether a read failed because its document expired, or was closed to replace it.
  const expired = (e: unknown, used: typeof doc) =>
    (e as { status?: number }).status === 401 || used !== doc || reopening !== undefined;
  async function recover<T>(read: () => Promise<T>) {
    const used = doc;
    try {
      return await read();
    } catch (e) {
      if (signal.aborted || !expired(e, used)) throw e;
      if (used === doc) await reopen();
      return read();
    }
  }
  const load = (n: number) => recover(() => doc.getPage(n + 1));
  async function render(n: number, width: number) {
    const page = await load(n);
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
      page.render({ canvas, viewport, recordImages: true }).promise,
    ]);
    // Kept by the page, because only its first drawing records them.
    const pictures = picturesOf(page.imageCoordinates ?? [], canvas);
    const image = await blobOf(canvas);
    page.cleanup();
    signal.throwIfAborted();
    return { url: URL.createObjectURL(image), content, natural, annotations, pictures };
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
  // A whole page is drawn for its size without a zoom. Zoomed in, the part in the window is
  // drawn again over it, with one pixel for each of the screen.
  type Sharp = { draw: Render; busy: boolean; again: boolean; density: number; area?: Area };
  const sharp = new WeakMap<HTMLElement, Sharp>();
  const inside = (a: Area, b: Area) =>
    a.left >= b.left && a.top >= b.top && a.right <= b.right && a.bottom <= b.bottom;
  async function drawDetail(box: HTMLElement, state: Sharp) {
    const img = box.querySelector("img");
    await img?.decode();
    if (!img || !box.isConnected) return;
    const screen = window.visualViewport;
    const density = devicePixelRatio * (screen?.scale ?? 1);
    const whole = settled(img.getBoundingClientRect());
    const frame = settled(box.getBoundingClientRect());
    const [x, y] = [screen?.offsetLeft ?? 0, screen?.offsetTop ?? 0];
    const [w, h] = [screen?.width ?? innerWidth, screen?.height ?? innerHeight];
    // The window and a margin, in pixels of the screen, as far as the page goes.
    const around = (margin: number) => ({
      left: Math.floor(Math.max(frame.left, x - w * margin) * density),
      top: Math.floor(Math.max(frame.top, y - h * margin) * density),
      right: Math.ceil(Math.min(frame.right, x + w * (1 + margin)) * density),
      bottom: Math.ceil(Math.min(frame.bottom, y + h * (1 + margin)) * density),
    });
    const part = (a: Area) => ({
      left: (a.left / density - whole.left) / whole.width,
      top: (a.top / density - whole.top) / whole.height,
      right: (a.right / density - whole.left) / whole.width,
      bottom: (a.bottom / density - whole.top) / whole.height,
    });
    const old = box.querySelector(".detail");
    const visible = around(0);
    const needed = whole.width * density * 0.98;
    if (img.naturalWidth >= needed || visible.right <= visible.left || visible.bottom <= visible.top) {
      old?.remove();
      state.area = undefined;
      return;
    }
    const margin = Math.min(0.5, Math.max(0, (Math.sqrt(12e6 / (w * h * density ** 2)) - 1) / 2));
    // Drawn again before a drag reaches the edge.
    if (state.area && state.density >= needed && inside(part(around(margin / 3)), state.area)) return;
    const { left, top, right, bottom } = around(margin);
    const page = await load(Number(box.dataset.pdf));
    const canvas = el("canvas");
    canvas.width = right - left;
    canvas.height = bottom - top;
    const viewport = page.getViewport({
      scale: (whole.width * density) / state.draw.natural.width,
      offsetX: whole.left * density - left,
      offsetY: whole.top * density - top,
    });
    await page.render({ canvas, viewport }).promise;
    page.cleanup();
    if (!box.isConnected) return;
    const area = part({ left, top, right, bottom });
    const detail = el("div", "detail", canvas);
    const percent = (of: number) => `${of * 100}%`;
    detail.style.left = percent((left / density - frame.left) / frame.width);
    detail.style.top = percent((top / density - frame.top) / frame.height);
    detail.style.width = percent((right - left) / density / frame.width);
    detail.style.height = percent((bottom - top) / density / frame.height);
    if (state.draw.pictures.length) {
      const kept = el("canvas", "kept");
      kept.width = canvas.width;
      kept.height = canvas.height;
      kept.getContext("2d")?.drawImage(canvas, 0, 0);
      kept.style.clipPath = clip(state.draw.pictures, area);
      detail.append(kept);
    }
    // The last one stays until here, so that the page never goes back to the soft drawing.
    old?.remove();
    box.insertBefore(detail, box.querySelector(".layer"));
    state.area = area;
    state.density = whole.width * density;
  }
  // One drawing at a time, and one more if the page moved meanwhile.
  function sharpen(box: HTMLElement) {
    const state = sharp.get(box);
    if (!state || box.closest(".leaf")) return;
    state.again = state.busy;
    if (state.busy) return;
    state.busy = true;
    drawDetail(box, state)
      // Without it the page is only less sharp.
      .catch(() => {
        state.again = false;
      })
      .finally(() => {
        state.busy = false;
        if (state.again && box.isConnected) sharpen(box);
      });
  }
  async function destinationPage(destination: string | unknown[]) {
    const dest = typeof destination === "string" ? await doc.getDestination(destination) : destination;
    if (!dest?.length) return;
    const n = typeof dest[0] === "number" ? dest[0] : await doc.getPageIndex(dest[0]);
    if (Number.isInteger(n) && n >= 0 && n < doc.numPages) return n;
  }
  async function follow(destination: string | unknown[]) {
    const page = await recover(() => destinationPage(destination));
    if (!signal.aborted && page !== undefined) goPage(page);
  }
  async function readContents() {
    const used = doc;
    const entries: Contents = [];
    const outline = await doc.getOutline();
    async function bookmarkPage(item: (typeof outline)[number]) {
      if (!item.dest || item.url || item.unsafeUrl) return;
      return destinationPage(item.dest).catch((e) => {
        // A broken bookmark is left out; an expired document is read again.
        if (expired(e, used)) throw e;
        return undefined;
      });
    }
    async function visit(items: typeof outline, depth: number) {
      for (const item of items) {
        signal.throwIfAborted();
        const name = item.title?.trim();
        const page = name ? await bookmarkPage(item) : undefined;
        if (page !== undefined) entries.push({ name, page, depth });
        // Children of an unusable heading keep their place in the outline.
        if (item.items?.length) await visit(item.items, page === undefined ? depth : depth + 1);
      }
    }
    if (outline) await visit(outline, 0);
    chapterRanges(entries, doc.numPages);
    return entries;
  }
  const loadContents = () => recover(readContents);
  const places = new WeakMap<HTMLElement, { n: number; area: Area }>();
  function pictureButtons({ natural, pictures }: Render, n: number) {
    return joined(pictures).flatMap((area) => {
      const w = (area.right - area.left) * natural.width;
      const h = (area.bottom - area.top) * natural.height;
      // Not icons and lines, and not a picture that is the page: a press there turns pages.
      if (Math.min(w, h) < 40 || w * h > 0.8 * natural.width * natural.height) return [];
      const button = el("button", "picture");
      button.type = "button";
      button.setAttribute("aria-label", tr("Book image"));
      button.style.cssText = `left:${area.left * natural.width}px;top:${area.top * natural.height}px;width:${w}px;height:${h}px`;
      places.set(button, { n, area });
      return [button];
    });
  }
  async function drawPicture(place: HTMLElement) {
    const found = places.get(place);
    if (!found) throw new Error(tr("Unable to draw page"));
    const { n, area } = found;
    const page = await load(n);
    const natural = page.getViewport({ scale: 1 });
    const w = (area.right - area.left) * natural.width;
    const h = (area.bottom - area.top) * natural.height;
    // Enough pixels to go close, and few enough for a small device.
    const scale = Math.min(8, Math.sqrt(8e6 / (w * h)));
    const canvas = el("canvas");
    canvas.width = Math.ceil(w * scale);
    canvas.height = Math.ceil(h * scale);
    const viewport = page.getViewport({
      scale,
      offsetX: -area.left * natural.width * scale,
      offsetY: -area.top * natural.height * scale,
    });
    await page.render({ canvas, viewport }).promise;
    page.cleanup();
    const image = await blobOf(canvas);
    signal.throwIfAborted();
    return URL.createObjectURL(image);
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
    // Under the words, so that words on a picture can still be selected.
    box.append(...pictureButtons(draw, n));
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
    loadContents,
    ratio,
    page(n, size, marks) {
      const box = el("div", "pg coming");
      box.dataset.pdf = String(n);
      box.dataset.n = String(n + 1);
      const expected = ratio(n);
      const width = size.h * expected;
      function show() {
        get(n, Math.ceil(width * devicePixelRatio))
          .then((draw) => {
            if (!box.isConnected) return;
            const img = new Image();
            img.src = draw.url;
            img.alt = `${tr("Page")} ${n + 1}`;
            box.replaceChildren(img);
            if (draw.pictures.length) {
              // The page again, but only its pictures: black paper leaves their colors alone.
              const kept = new Image();
              kept.className = "kept";
              kept.src = draw.url;
              kept.alt = "";
              kept.style.clipPath = clip(draw.pictures);
              box.append(kept);
            }
            // The first render discovers the page dimensions and triggers a reflow.
            // Only expose clickable notes once that reflow has replaced the provisional page.
            if (expected === ratios[n] && !box.closest(".leaf")) {
              const words = layer(draw, width, marks, n);
              if (box.classList.contains("r")) words.style.left = "-100%";
              box.append(words);
            }
            box.classList.remove("coming");
            sharp.set(box, { draw, busy: false, again: false, density: 0 });
            sharpen(box);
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
    sharpen(root) {
      for (const box of root.querySelectorAll<HTMLElement>("[data-pdf]")) sharpen(box);
    },
    picture: drawPicture,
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
