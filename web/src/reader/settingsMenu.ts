import { el } from "./pages";

export function settingsMenu(how: HTMLElement, signal: AbortSignal) {
  const menu = el("div", "reading-options");
  menu.id = "reading-options";
  menu.setAttribute("role", "menu");
  menu.hidden = true;
  how.after(menu);
  let trigger: HTMLButtonElement | undefined;
  let timer = 0;

  function close() {
    clearTimeout(timer);
    trigger?.setAttribute("aria-expanded", "false");
    trigger = undefined;
    menu.hidden = true;
    menu.replaceChildren();
  }
  function leave() {
    clearTimeout(timer);
    timer = window.setTimeout(() => {
      if (!menu.matches(":hover,:focus-within") && !trigger?.matches(":hover")) close();
    }, 180);
  }
  menu.onpointerenter = () => clearTimeout(timer);
  menu.onpointerleave = leave;
  signal.addEventListener("abort", () => {
    close();
    menu.remove();
  });
  document.addEventListener(
    "pointerdown",
    (e) => {
      if (!e.composedPath().includes(menu) && !trigger?.contains(e.target as Node)) close();
    },
    { signal },
  );
  document.addEventListener(
    "focusin",
    (e) => {
      if (!menu.contains(e.target as Node) && e.target !== trigger) close();
    },
    { signal },
  );
  document.addEventListener(
    "keydown",
    (e) => {
      if (!trigger) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        const button = trigger;
        close();
        button.focus();
      }
    },
    { signal, capture: true },
  );
  menu.onkeydown = (e) => {
    e.stopPropagation();
    const items = Array.from(menu.querySelectorAll("button"));
    const i = items.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "Tab") {
      trigger?.focus();
      close();
      return;
    }
    const next = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: items.length - 1 };
    if (!Object.hasOwn(next, e.key)) return;
    e.preventDefault();
    items[(next[e.key as keyof typeof next] + items.length) % items.length].focus();
  };
  function button(label: string, list: string[], index: number, select: (i: number) => void) {
    const b = el("button", "to", list[index]);
    b.setAttribute("aria-label", `${label}: ${list[index]}`);
    b.setAttribute("aria-haspopup", "menu");
    b.setAttribute("aria-controls", menu.id);
    b.setAttribute("aria-expanded", "false");
    function open(focus: boolean) {
      clearTimeout(timer);
      if (trigger !== b) {
        close();
        trigger = b;
        b.setAttribute("aria-expanded", "true");
        menu.setAttribute("aria-label", label);
        list.forEach((value, i) => {
          const option = el("button", "", value);
          option.tabIndex = -1;
          option.setAttribute("role", "menuitemradio");
          option.setAttribute("aria-checked", String(i === index));
          option.onclick = () => {
            const position = Array.from(how.children).indexOf(b);
            close();
            if (i !== index) select(i);
            (how.children[position] as HTMLElement)?.focus();
          };
          menu.append(option);
        });
        menu.hidden = false;
        const chosen = menu.children[index] as HTMLElement;
        menu.scrollTop = chosen.offsetTop - (menu.clientHeight - chosen.offsetHeight) / 2;
        const rect = b.getBoundingClientRect();
        const foot = how.parentElement!.getBoundingClientRect();
        menu.style.bottom = `${foot.bottom - rect.top}px`;
        menu.style.left = `${Math.max(8, Math.min(rect.left + rect.width / 2 - menu.offsetWidth / 2, innerWidth - menu.offsetWidth - 8)) - foot.left}px`;
      }
      if (focus) (menu.children[index] as HTMLElement).focus({ preventScroll: true });
    }
    b.onpointerenter = (e) => {
      if (e.pointerType === "mouse") open(false);
    };
    b.onpointerleave = leave;
    b.onclick = () => open(true);
    b.onkeydown = (e) => {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        e.stopPropagation();
        open(true);
      }
    };
    return b;
  }
  return { button, close };
}
