import { api, queryClient, type Schema } from "../api/client";
import { tr } from "../i18n";
import type { Mark, Pages } from "./pages";
import { element } from "./pages";

type Notify = (text: string) => void;
export function progress(path: string, notify: Notify, signal: AbortSignal) {
  const url = `${path}/progress`;
  let timer = 0,
    sent = -Infinity;
  let pending: Schema["SaveProgressRequest"] | undefined;
  let saving = false,
    due = false;
  async function flush() {
    clearTimeout(timer);
    if (!pending) return;
    if (saving) {
      due = true;
      return;
    }
    saving = true;
    due = false;
    sent = performance.now();
    const value = pending;
    pending = undefined;
    try {
      await api(url, { method: "PUT", body: JSON.stringify(value), keepalive: true });
      await queryClient.invalidateQueries({
        predicate: (q) => q.queryKey[0] === url || String(q.queryKey[0]).startsWith("/me/reading"),
      });
    } catch {
      notify(tr("Your place was not saved. We’ll try again on the next page."));
    } finally {
      saving = false;
      if (due) void flush();
    }
  }
  const flushOnExit = () => {
    void flush();
  };
  window.addEventListener("pagehide", flushOnExit, { signal });
  document.addEventListener(
    "visibilitychange",
    () => {
      if (document.hidden) void flush();
    },
    { signal },
  );
  signal.addEventListener("abort", flushOnExit);
  return {
    schedule(locator: string, percent: number) {
      pending = { locator, percent };
      due = false;
      clearTimeout(timer);
      timer = window.setTimeout(flushOnExit, Math.max(2000, 5000 - (performance.now() - sent)));
    },
  };
}

function selectedRange(root: HTMLElement, selection: Selection) {
  const roots = Array.from(root.querySelectorAll(".pg")).flatMap((pg) =>
    pg.shadowRoot ? [pg.shadowRoot] : [],
  );
  let range: Range;
  if (selection.getComposedRanges) {
    const r = selection.getComposedRanges({ shadowRoots: roots })[0];
    if (!r || r.startContainer.getRootNode() !== r.endContainer.getRootNode()) return;
    range = new Range();
    range.setStart(r.startContainer, r.startOffset);
    range.setEnd(r.endContainer, r.endOffset);
  } else if (selection.rangeCount) {
    range = selection.getRangeAt(0);
  } else {
    return;
  }
  return range;
}

async function writeBookmark(url: string, old?: Mark, next?: Mark) {
  if (old && !old.id) throw new Error(tr("Bookmark was not created"));
  const existingMethod = next ? "PUT" : "DELETE";
  const method = old ? existingMethod : "POST";
  const data = old && next ? { note: next.note, quote: next.quote } : next;
  const body = data ? JSON.stringify(data) : undefined;
  const result = await api<Schema["Bookmark"]>(old ? `${url}/${old.id}` : url, { method, body });
  if (next) Object.assign(next, result);
  await queryClient.invalidateQueries({ predicate: (q) => String(q.queryKey[0]).startsWith(url) });
}
type NoteOptions = {
  root: HTMLElement;
  path: string;
  get: () => Pages;
  marks: Mark[];
  first: () => number;
  shown: () => number[];
  redraw: () => void;
  notify: Notify;
  signal: AbortSignal;
};
export function notes({
  root,
  path,
  get,
  marks,
  first,
  shown,
  redraw,
  notify,
  signal,
}: Readonly<NoteOptions>) {
  const url = `${path}/bookmarks`;
  const form = element<HTMLFormElement>(root, "#read-note");
  const drop = element<HTMLButtonElement>(form, ".drop");
  const field = element<HTMLTextAreaElement>(form, "textarea");
  const pick = element<HTMLButtonElement>(root, "#read-pick");
  const peek = root.querySelector<HTMLElement>("#read-peek");
  let current: Mark | undefined;
  let selected: Mark | undefined;
  let queue = Promise.resolve();
  function closeNote() {
    if (peek) peek.hidden = true;
    form.hidden = true;
    current = undefined;
    pick.hidden = true;
  }
  function edit(m: Mark) {
    if (peek) peek.hidden = true;
    current = m;
    pick.hidden = true;
    form.hidden = false;
    field.value = m.note;
    drop.textContent = marks.includes(m) ? tr("Remove") : tr("Cancel");
    getSelection()?.removeAllRanges();
    field.focus();
  }
  function change(old: Mark | undefined, next?: Mark) {
    const index = old ? marks.indexOf(old) : marks.length;
    if (index < 0) return;
    if (old) marks.splice(index, 1);
    if (next) marks.splice(index, 0, next);
    redraw();
    queue = queue.then(() => persist(index, old, next));
  }

  async function persist(index: number, old?: Mark, next?: Mark) {
    try {
      await writeBookmark(url, old, next);
    } catch {
      const existing = next ? marks.indexOf(next) : -1;
      if (existing >= 0) marks.splice(existing, 1);
      if (old?.id) marks.splice(index, 0, old);
      notify(tr("Couldn’t save this bookmark. Your change was undone."));
      redraw();
    }
  }
  form.onsubmit = (e) => {
    e.preventDefault();
    if (!current) return;
    const note = field.value.trim();
    if (!note && current.quote) {
      field.focus();
      return;
    }
    change(marks.includes(current) ? current : undefined, { ...current, note });
    closeNote();
  };
  field.onkeydown = (e) => {
    if (e.key === "Escape") closeNote();
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) form.requestSubmit();
  };
  drop.onclick = () => {
    if (current && marks.includes(current)) change(current);
    closeNote();
  };
  element<HTMLButtonElement>(root, "#read-mark").onclick = () => {
    const pages = get();
    if (!pages?.count) return;
    const mark = marks.find(
      (m) => !m.quote && !m.locator.includes(",") && shown().includes(pages.find(m.locator)),
    );
    if (mark?.note) return edit(mark);
    if (mark) change(mark);
    else change(undefined, { locator: pages.locate(first()), percent: pages.percent(first()), note: "" });
  };
  function choose() {
    pick.hidden = true;
    const selection = getSelection();
    if (!selection || !form.hidden || !get()) return;
    const range = selectedRange(root, selection);
    if (!range || range.collapsed) return;
    const pg = range.startContainer.parentElement?.closest<HTMLElement>(".pg");
    const locator =
      get().select?.(range) ?? (pg?.dataset.pdf ? get().locate(Number(pg.dataset.pdf)) : undefined);
    const quote = range.toString().slice(0, 1000);
    const rect = range.getClientRects()[0];
    if (!locator || locator.length > 1024 || !rect || !quote.trim()) return;
    selected = { quote, locator, percent: get().percent(get().find(locator)), note: "" };
    pick.hidden = false;
    pick.style.left = `${Math.max(8, Math.min(innerWidth - pick.offsetWidth - 8, rect.left))}px`;
    pick.style.top = `${Math.max(8, rect.top - 54)}px`;
  }
  document.addEventListener("selectionchange", choose, { signal });
  pick.onpointerdown = (e) => e.preventDefault();
  pick.onclick = () => {
    if (selected) edit(selected);
  };
  function noted(e: Event) {
    return e.composedPath().find((x): x is HTMLElement => x instanceof HTMLElement && x.matches(".noted"));
  }
  function showNote(e: Event) {
    if (!peek) return;
    const line = noted(e);
    const note = line && marks[Number(line.dataset.note)]?.note;
    peek.hidden = true;
    if (!line || !note || !form.hidden || !getSelection()?.isCollapsed) return;
    peek.textContent = note;
    peek.hidden = false;
    const rect = line.getBoundingClientRect();
    peek.style.left = Math.max(12, Math.min(innerWidth - peek.offsetWidth - 12, rect.left)) + "px";
    peek.style.top = Math.max(12, rect.top - peek.offsetHeight - 10) + "px";
  }
  function hideNote() {
    if (peek) peek.hidden = true;
  }
  root.addEventListener("pointerover", showNote, { signal });
  root.addEventListener("pointerout", hideNote, { signal });
  root.addEventListener("focusin", showNote, { signal });
  root.addEventListener("focusout", hideNote, { signal });
  root.addEventListener("scroll", hideNote, { signal, capture: true });
  function open(e: Event) {
    const line = noted(e);
    const m = line && marks[Number(line.dataset.note)];
    if (m) {
      e.preventDefault();
      edit(m);
    }
  }
  root.addEventListener("click", open, { signal });
  root.addEventListener(
    "keydown",
    (e) => {
      if (e.key === "Enter") open(e);
    },
    { signal },
  );
  closeNote();
  return { edit, closeNote };
}
