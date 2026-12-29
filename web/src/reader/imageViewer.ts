import { tr } from "../i18n";
import { el, element } from "./pages";

const largest = 8;
const line = "M2 5.400C40 3.200 78 6.800 118 5c42-1.800 80 1.900 120-.3";
const icon = (path: string) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${path}"/></svg>`;

export function imageViewer(root: HTMLElement, signal: AbortSignal) {
  const dialog = el("dialog", "image-viewer");
  dialog.setAttribute("aria-label", tr("Book image"));
  const image = el("img");
  image.draggable = false;
  // The room of the whole picture. A larger one goes past it, under the controls.
  const room = el("div", "image-room", image);
  const viewport = el("div", "image-viewport", room);
  let scale = 1,
    x = 0,
    y = 0;
  function draw(next: number) {
    const before = scale;
    scale = Math.max(1, Math.min(largest, next));
    // What is in the middle stays there.
    x *= scale / before;
    y *= scale / before;
    const dx = Math.max(0, (image.width * scale - room.clientWidth) / 2);
    const dy = Math.max(0, (image.height * scale - room.clientHeight) / 2);
    x = Math.max(-dx, Math.min(dx, x));
    y = Math.max(-dy, Math.min(dy, y));
    image.style.transform = `translate(${x}px,${y}px) scale(${scale})`;
    dialog.classList.toggle("zoomed", scale > 1);
    // Each step of the line multiplies the size, so it feels the same everywhere.
    const place = Math.log(scale) / Math.log(largest);
    slide.value = String(place);
    slide.setAttribute("aria-valuetext", `${Math.round(100 * scale)}%`);
    inked.style.strokeDashoffset = String(1 - place);
  }
  function fit() {
    const { naturalWidth: w, naturalHeight: h } = image;
    // A drawing without a size of its own takes the whole room.
    const ratio = w && h ? Math.min(room.clientWidth / w, room.clientHeight / h) : 0;
    image.width = ratio ? w * ratio : room.clientWidth;
    image.height = ratio ? h * ratio : room.clientHeight;
    draw(scale);
  }
  function button(cls: string, title: string, path: string, action: () => void) {
    const b = el("button", cls);
    b.type = "button";
    b.setAttribute("aria-label", title);
    b.innerHTML = icon(path);
    b.onclick = action;
    return b;
  }
  const slide = el("input");
  slide.type = "range";
  slide.min = "0";
  slide.max = "1";
  slide.step = "0.01";
  slide.setAttribute("aria-label", tr("Zoom"));
  slide.oninput = () => draw(largest ** Number(slide.value));
  const track = el("div", "rd-line");
  track.innerHTML = `<svg viewBox="0 0 240 10" preserveAspectRatio="none" aria-hidden="true"><path d="${line}"/><path class="inked" pathLength="1" d="${line}"/></svg>`;
  track.append(slide);
  const inked = element<SVGPathElement>(track, ".inked");
  const minus = "M5.200 12.100c4.500-.2 9.100-.1 13.600-.1";
  dialog.append(
    viewport,
    button("icon image-close", tr("Close image"), "m6 6 12 12M18 6 6 18", () => dialog.close()),
    el(
      "div",
      "image-tools",
      button("icon", tr("Zoom out"), minus, () => draw(scale / 1.5)),
      track,
      button("icon", tr("Zoom in"), `${minus}M12 5.200c.1 4.500 0 9.100.1 13.600`, () => draw(scale * 1.5)),
    ),
  );
  root.append(dialog);
  image.onload = fit;
  const size = new ResizeObserver(fit);
  size.observe(room);
  signal.addEventListener("abort", () => {
    size.disconnect();
    dialog.remove();
  });
  viewport.onwheel = (e) => {
    e.preventDefault();
    draw(scale * Math.exp(-e.deltaY / 350));
  };
  viewport.onpointerdown = (e) => viewport.setPointerCapture(e.pointerId);
  viewport.onpointermove = (e) => {
    if (!viewport.hasPointerCapture(e.pointerId)) return;
    x += e.movementX;
    y += e.movementY;
    draw(scale);
  };
  viewport.onclick = () => {
    if (scale === 1) draw(2);
  };
  dialog.onkeydown = (e) => {
    if (e.key === "+" || e.key === "=") draw(scale * 1.5);
    if (e.key === "-") draw(scale / 1.5);
    if (e.key === "0") draw(1);
  };
  function open(src: string, alt: string) {
    image.src = src;
    image.alt = alt;
    if (!dialog.open) dialog.showModal();
    draw(1);
  }
  root.addEventListener(
    "click",
    (event) => {
      const target = event.composedPath()[0];
      if (!(target instanceof HTMLImageElement) || !target.closest(".flow") || target.closest("a[href]"))
        return;
      open(target.src, target.alt);
    },
    { signal },
  );
  return {
    // A picture drawn for this, which is let go when the viewer closes.
    open(url: string) {
      open(url, tr("Book image"));
      dialog.addEventListener("close", () => URL.revokeObjectURL(url), { once: true });
    },
  };
}
