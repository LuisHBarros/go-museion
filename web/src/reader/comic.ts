import { api, request } from "../api/client";
import { tr } from "../i18n";
import { el, numbered, type Pages } from "./pages";

export async function comic(path: string, signal: AbortSignal, resize: () => void): Promise<Pages> {
  const { count } = await api<{ count: number }>(path, { signal });
  const ratios: number[] = [];
  const ratio = (n: number) => ratios[n] || ratios[0] || 0.7;
  const cache = new Map<number, Promise<HTMLImageElement>>();
  const urls = new Set<string>();
  const queue: Array<() => void> = [];
  let active = 0;
  function next() {
    while (active < 3 && queue.length && !signal.aborted) queue.shift()?.();
  }
  async function load(n: number) {
    const body = await (await request(`${path}/${n}`, { signal })).blob();
    signal.throwIfAborted();
    const img = new Image();
    img.src = URL.createObjectURL(body);
    img.alt = `${tr("Page")} ${n + 1}`;
    urls.add(img.src);
    await img.decode();
    if (!ratios[n]) {
      const estimate = ratio(n);
      ratios[n] = img.naturalWidth / img.naturalHeight;
      if (ratios[n] !== estimate) resize();
    }
    return img;
  }
  function get(n: number) {
    const existing = cache.get(n);
    if (existing) return existing;
    const promise = new Promise<HTMLImageElement>((resolve, reject) => {
      queue.push(() => {
        active++;
        void load(n)
          .then(resolve, reject)
          .finally(() => {
            active--;
            next();
          });
      });
      next();
    });
    cache.set(n, promise);
    void promise.catch(() => cache.delete(n));
    return promise;
  }
  return {
    ...numbered(count, 0),
    ratio,
    page(n) {
      const box = el("div", "pg coming");
      box.dataset.n = String(n + 1);
      function show() {
        get(n)
          .then((img) => {
            box.replaceChildren(img.cloneNode());
            box.classList.remove("coming");
          })
          .catch(() => {
            const button = el("button", "lost", tr("Try again"));
            button.onclick = show;
            box.replaceChildren(button);
          });
      }
      show();
      return box;
    },
    preview(indices) {
      for (const n of indices) void get(n);
      for (const [n, img] of cache)
        if (!indices.includes(n)) {
          cache.delete(n);
          void img.then(
            (i) => {
              URL.revokeObjectURL(i.src);
              urls.delete(i.src);
            },
            () => {},
          );
        }
    },
    close() {
      queue.length = 0;
      for (const url of urls.values()) URL.revokeObjectURL(url);
      cache.clear();
    },
  };
}
