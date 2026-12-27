import { tr } from "../i18n";
import { el } from "./pages";

export function imageViewer(root: HTMLElement, signal: AbortSignal) {
  const dialog = el("dialog", "image-viewer");
  dialog.setAttribute("aria-label", tr("Book image"));
  const image = el("img");
  image.draggable = false;
  const viewport = el("div", "image-viewport", image);
  const controls = el("div", "image-tools");
  dialog.append(viewport, controls);
  root.append(dialog);
  signal.addEventListener("abort", () => dialog.remove());
  let scale = 1,
    x = 0,
    y = 0;
  function draw(next: number) {
    scale = Math.max(1, Math.min(8, next));
    const dx = Math.max(0, (image.width * scale - viewport.clientWidth) / 2);
    const dy = Math.max(0, (image.height * scale - viewport.clientHeight) / 2);
    x = Math.max(-dx, Math.min(dx, x));
    y = Math.max(-dy, Math.min(dy, y));
    image.style.transform = `translate(${x}px,${y}px) scale(${scale})`;
    viewport.style.cursor = scale > 1 ? "grab" : "zoom-in";
  }
  function button(label: string, title: string, action: () => void) {
    const b = el("button", "", label);
    b.setAttribute("aria-label", title);
    b.onclick = action;
    controls.append(b);
  }
  button("−", tr("Zoom out"), () => draw(scale / 1.5));
  button(tr("Fit"), tr("Fit image"), () => draw(1));
  button("+", tr("Zoom in"), () => draw(scale * 1.5));
  button("×", tr("Close image"), () => dialog.close());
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
  root.addEventListener(
    "click",
    (event) => {
      const target = event.composedPath()[0];
      if (!(target instanceof HTMLImageElement) || !target.closest(".flow") || target.closest("a[href]"))
        return;
      image.src = target.src;
      image.alt = target.alt;
      dialog.showModal();
      draw(1);
    },
    { signal },
  );
}
