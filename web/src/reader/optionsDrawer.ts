import { el, element } from "./pages";
import { ruler } from "./ruler";

export type Option = {
  kind: string;
  label: string;
  list: string[];
  index: number;
  select: (i: number) => void;
};
// How far a finger moves up or down, in pixels, before it opens or closes the drawer.
const pull = 36;

// On a phone the options are one line, which opens a drawer with all of them. Wider
// screens have the sentence instead: reader.css shows one or the other.
export function optionsDrawer(root: HTMLElement, changed: () => void, signal: AbortSignal) {
  const foot = element(root, ".rd-foot");
  const line = element<HTMLButtonElement>(root, "#read-options");
  const drawer = element(root, "#read-drawer");
  const veil = element(root, "#read-veil");
  const phone = matchMedia("(max-width: 600px)");
  const isOpen = () => !drawer.hidden;

  function toggle(open: boolean) {
    if (open === isOpen()) return;
    if (!open && drawer.contains(document.activeElement)) line.focus();
    if (!open) for (const row of rows.values()) row.close?.();
    drawer.hidden = veil.hidden = !open;
    if (open) for (const row of rows.values()) row.open?.();
    foot.classList.toggle("open", open);
    line.setAttribute("aria-expanded", String(open));
    changed();
  }
  const close = () => toggle(false);
  line.onclick = () => toggle(!isOpen());
  veil.onclick = close;
  phone.addEventListener("change", close, { signal });
  signal.addEventListener("abort", () => {
    close();
    drawer.replaceChildren();
  });
  // Before the reader's own Escape, which leaves the book.
  document.addEventListener(
    "keydown",
    (e) => {
      if (e.key !== "Escape" || !isOpen() || document.querySelector("dialog[open]")) return;
      e.preventDefault();
      e.stopPropagation();
      close();
    },
    { signal, capture: true },
  );

  let start: number | undefined;
  let pulled = false;
  foot.addEventListener(
    "pointerdown",
    (e) => {
      pulled = false;
      const held = e.pointerType === "mouse" || (e.target as Element).closest("#read-slide");
      start = held || !phone.matches ? undefined : e.clientY;
    },
    { signal },
  );
  // On the window: the finger may leave the footer before it is lifted.
  window.addEventListener(
    "pointerup",
    (e) => {
      const moved = start === undefined ? 0 : e.clientY - start;
      start = undefined;
      if (Math.abs(moved) < pull) return;
      pulled = true;
      toggle(moved < 0);
    },
    { signal },
  );
  // The browser took the finger, to slide the ruler.
  window.addEventListener(
    "pointercancel",
    () => {
      start = undefined;
    },
    { signal },
  );
  // A pull that ends on a control must not press it too.
  foot.addEventListener(
    "click",
    (e) => {
      if (!pulled) return;
      pulled = false;
      e.preventDefault();
      e.stopPropagation();
    },
    { signal, capture: true },
  );

  type Row = { group: HTMLElement; show(option: Option): void; open?(): void; close?(): void };
  function row({ kind, label, list }: Option): Row {
    const group = el("div", kind, el("span", "", label));
    group.setAttribute("role", "radiogroup");
    group.setAttribute("aria-label", label);
    let select: (i: number) => void;
    if (kind === "size") {
      const drum = ruler(kind, list, (i) => select(i));
      group.append(drum.box);
      const show = (option: Option) => {
        select = option.select;
        drum.show(option.index);
      };
      return { group, show, open: drum.open, close: drum.close };
    }
    const inputs = list.map((name, i) => {
      const input = el("input");
      input.type = "radio";
      input.name = `read-${kind}`;
      input.onchange = () => select(i);
      group.append(el("label", "", input, el("span", "", name)));
      return input;
    });
    const show = (option: Option) => {
      select = option.select;
      inputs[option.index].checked = true;
    };
    return { group, show };
  }
  // A row stays the same element while it is shown, so a choice does not take the focus
  // from it, or stop the ruler under the finger.
  const rows = new Map<string, Row>();
  function show(sentence: string, label: string, options: Option[]) {
    element(line, "span").textContent = sentence;
    line.setAttribute("aria-label", `${label}: ${sentence}`);
    const kinds = options.map((option) => option.kind);
    for (const [kind, { group }] of rows)
      if (!kinds.includes(kind)) {
        group.remove();
        rows.delete(kind);
      }
    options.forEach((option, i) => {
      const known = rows.get(option.kind);
      const shown = known ?? row(option);
      rows.set(option.kind, shown);
      if (!known) drawer.insertBefore(shown.group, drawer.children[i] ?? null);
      shown.show(option);
    });
  }
  return { show, close, isOpen };
}
