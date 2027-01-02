import { ApiError, allPages, api, queryClient, type Schema } from "../api/client";
import { language, tr } from "../i18n";
import { comic } from "./comic";
import { imageViewer } from "./imageViewer";
import { notes, progress } from "./marks";
import { openingScreen } from "./opening";
import { type Option, optionsDrawer } from "./optionsDrawer";
import { type Contents, el, element, type Mark, type Pages, type Size } from "./pages";
import { settingsMenu } from "./settingsMenu";

type Side = { n: number; half: string };
type Spread = { left: Side | null; right: Side | null };
type Turn = {
  idle: boolean;
  frame: number;
  late: number;
  to: number;
  from: number;
  t: number;
  home: number;
  goal: number;
  many: number;
  set(t: number): void;
};
type Grab = {
  x: number;
  y: number;
  z: number;
  lx: number;
  ly: number;
  t: number;
  at: number;
  pinch?: number;
  wider?: number;
  moving?: boolean;
  none?: { to: number };
  turn?: Turn;
  picture?: HTMLElement | null;
};
const between = (a: number, b: number, t: number) => a + (b - a) * t;
const clamp = (v: number, a: number, b: number) => Math.min(b, Math.max(a, v));
const modes = [tr("Two pages"), tr("One page"), tr("One long strip")];
// Letters, in pixels.
const smallest = 10;
const largest = 32;
const sizes = Array.from({ length: largest - smallest + 1 }, (_, i) => smallest + i);
// Browsers may still hold one of the four sizes there were before, by its place in the list.
const namedSizes = [16, 17, 23, 28];
const papers = ["white", "cream", "black", "publisher"];

function pinchDirection(scale: number) {
  if (scale > 1.2) return 1;
  return scale < 0.83 ? -1 : 0;
}

function currentBookmark(entries: Contents, visible: number) {
  let current = -1;
  for (const [index, entry] of entries.entries()) {
    if (entry.page <= visible && (current < 0 || entry.page >= entries[current].page)) current = index;
  }
  return current;
}

function chapterEnd(entries: Contents, start: number) {
  let end = start + 1;
  while (entries[end]?.depth) end++;
  return end;
}
function chapterState(index: number, current: number, end: number, passed: boolean) {
  if (index <= current && current < end) return "Here";
  return passed ? "Passed" : "Ahead";
}

export function mount(root: HTMLElement, id: number, goal: string | null, navigate: (id?: number) => void) {
  const back = () => navigate();
  const controller = new AbortController();
  const signal = controller.signal;
  const $ = (key: string) => (key === "screen-read" ? root : element(root, `#${key}`));
  const desk = $("read-desk"),
    strip = $("read-strip"),
    stage = $("read-stage"),
    slide = $("read-slide") as HTMLInputElement;
  const path = `/library/books/${id}`;
  const viewer = imageViewer(root, signal);
  const calm = matchMedia("(prefers-reduced-motion:reduce)");
  const lens = { z: 1, x: 0, y: 0 };
  const usual = { view: -1, rtl: false, face: 3, size: 17, paper: 3 };
  const look = { ...usual };
  const view = () => ["two", "one", "strip"][look.view] || (innerWidth > innerHeight * 1.05 ? "two" : "one");
  let count = 0,
    at = 0,
    opened = false,
    reflowing = false,
    ended = false,
    wordy = false,
    text = false,
    anchor = "",
    key = "";
  let bookInfo: Schema["Book"];
  let outline: Contents = [];
  let pages: Pages,
    paper: Size,
    spreads: Spread[] = [],
    marks: Mark[] = [];
  // Only the way back works until the saved page is there.
  const controls = [desk, strip];
  const opening = openingScreen(root, calm, signal);
  // The page number in the address. A text has no pages until they are counted.
  let goalPage = goal && /^\d+$/.test(goal) ? Number(goal) : 0;
  const lined = (m: Mark) => !!m.quote || m.locator.includes(",");
  let message = 0,
    idle = 0,
    layoutTimer = 0;
  function notify(msg: string) {
    $("read-status").textContent = msg;
    clearTimeout(message);
    message = window.setTimeout(() => {
      $("read-status").textContent = "";
    }, 4000);
  }
  function onDesk<K extends keyof HTMLElementEventMap>(
    event: K,
    listener: (e: HTMLElementEventMap[K]) => void,
  ) {
    desk.addEventListener(event, listener, { signal, passive: false });
  }
  const save = progress(path, notify, signal);
  const { edit, closeNote } = notes({
    root,
    path,
    get: () => pages,
    marks,
    first: () => first(),
    shown: () => shown(),
    redraw,
    notify,
    signal,
  });
  function plan() {
    const side = (n: number, half = "") => ({ n, half });
    const pair = (a: Side | null, b: Side | null) =>
      look.rtl ? { left: b, right: a } : { left: a, right: b };
    if (view() !== "two") {
      spreads = Array.from({ length: count }, (_, n) => pair(null, side(n)));
      return;
    }
    const wide = (n: number) => !text && pages.ratio(n) > 1.15;
    const list: Spread[] = [];
    for (let n = 0; n < count; n++) {
      if (wide(n)) {
        list.push({ left: side(n, "l"), right: side(n, "r") });
      } else if (n === 0) {
        list.push(pair(null, side(0)));
      } else if (n + 1 < count && !wide(n + 1)) {
        list.push(pair(side(n), side(n + 1)));
        n++;
      } else list.push(pair(side(n), null));
    }
    spreads = list;
  }
  const shown = (s = spreads[at]) =>
    [s.left, s.right]
      .filter((p): p is Side => p !== null)
      .map((p) => p.n)
      .sort((a, b) => a - b);
  const first = (s?: Spread) => shown(s)[0],
    last = (s?: Spread) => shown(s).at(-1) ?? 0;
  const holding = (n: number) => spreads.findIndex((s) => shown(s).includes(n));

  // How large a page is on the screen: as large as fits, one or two next to each other.
  function size(p: Side | null) {
    if (!p) return paper;
    if (text) return paper;
    const r = pages.ratio(p.n) / (p.half ? 2 : 1),
      W = desk.clientWidth / (view() === "two" ? 2 : 1),
      H = desk.clientHeight;
    const h = Math.min(H, W / r);
    return { w: h * r, h };
  }

  function page(p: Side) {
    const dim = size(p);
    const box = pages.page(p.n, dim, marks);
    box.classList.add("pg");
    if (p.half) box.classList.add(p.half);
    box.style.width = `${dim.w}px`;
    box.style.height = `${dim.h}px`;
    return box;
  }
  function laid(p: Side | null, side: string) {
    // one page, flat, on its side of the spine
    if (!p) return [];
    const { w, h } = size(p),
      box = page(p),
      place = el("div", `side ${side}`, box);
    place.style.cssText = `width:${w}px;height:${h}px;left:${side === "left" ? -w : 0}px;top:${-h / 2}px`;
    const here = marks.filter((m) => pages.find(m.locator) === p.n);
    const m = here.find((m) => !lined(m));
    if (m && p.half !== "l") {
      const r = el("button", "ribbon");
      r.setAttribute(
        "aria-label",
        m.note ? `${tr("Your note")}: ${m.note}` : tr("Add a note to this bookmark"),
      );
      r.title = m.note || tr("Add a note");
      r.onclick = () => edit(m);
      place.append(r);
    }
    return [place];
  }
  // The stage's middle is the spine. A page that lies alone is moved to the middle of the window.
  function shift(s: Spread) {
    if (s.left && s.right) return 0;
    return s.left ? size(s.left).w / 2 : -size(s.right).w / 2;
  }
  function pile(s: Spread) {
    // the edges of the pages read, and of those to come
    if (view() !== "two" || count < 4) return [];
    const done = last(s) / (count - 1),
      [l, r] = look.rtl ? [1 - done, done] : [done, 1 - done];
    return (
      [
        ["left", l],
        ["right", r],
      ] as const
    ).flatMap(([side, much]) => {
      const p = s[side],
        w = Math.round(much * 11);
      if (!p || !w) return [];
      const b = size(p),
        e = el("i", "pile");
      e.style.cssText = `width:${w}px;height:${b.h - 4}px;top:${-b.h / 2 + 2}px;left:${side === "left" ? -b.w - w : b.w}px`;
      return [e];
    });
  }
  function rest() {
    if (signal.aborted || !spreads.length || view() === "strip") return;
    const s = spreads[at];
    stage.replaceChildren(
      ...pile(s),
      ...laid(s.left, "left"),
      ...laid(s.right, "right"),
      ...(s.left && s.right ? [fold(s)] : []),
    );
    // Perspective is only for a turn: browsers draw what is under it at its normal size, then
    // stretch it, so a zoomed page would be blurred.
    stage.style.transform = `translateX(${shift(s)}px)`;
  }
  function fold(s: Spread) {
    const f = el("i", "spine"),
      h = Math.max(size(s.left).h, size(s.right).h);
    f.style.cssText = `height:${h}px;top:${-h / 2}px`;
    return f;
  }
  /* ---------- Turning ---------- */
  // A sheet is cut into strips, each hinged to the one before it, so that it bends.
  // t goes from 0 (the sheet lies on the right) to 1 (it lies on the left).

  function sheet(front: Side | null, back: Side | null, near: Size) {
    // Each EPUB face includes a full chapter. Turn it as a single sheet.
    const strips = "contents" in pages ? 1 : 12;
    const lag = strips === 1 ? 0 : 0.42;
    const f = front && size(front),
      b = back && size(back),
      one = f || b || near;
    const w = Math.max(f?.w || 0, b?.w || 0) || one.w,
      h = Math.max(f?.h || 0, b?.h || 0) || one.h,
      each = w / strips;
    const root = el("div", "sheet-of-paper"),
      bits: { bit: HTMLElement; sa: HTMLElement; sz: HTMLElement }[] = [];
    root.inert = true;
    root.style.cssText = `top:${-h / 2}px;height:${h}px`;
    const blank = () => {
      const e = el("div", "pg blank");
      e.style.cssText = `width:${w}px;height:${h}px`;
      return e;
    };
    let parent = root;
    for (let i = 0; i < strips; i++) {
      const face = (p: Side | null, s: Size | null, back = false) => {
        const e = p ? page(p) : blank(),
          shade = el("i", "shade"),
          box = el("div", back ? "leaf back" : "leaf", e, shade);
        box.style.width = `${each + 0.7}px`;
        e.style.left = `${back ? (i + 1) * each - (s?.w || w) : -i * each}px`;
        e.style.top = `${(h - (s?.h || h)) / 2}px`;
        shade.style.cssText = `height:${s?.h || h}px;top:${(h - (s?.h || h)) / 2}px`;
        return [box, shade];
      };
      const [a, sa] = face(front, f),
        [z, sz] = face(back, b, true),
        bit = el("div", "bit-of-paper", a, z);
      bit.style.left = i ? `${each}px` : "0";
      parent.append(bit);
      parent = bit;
      bits.push({ bit, sa, sz });
    }
    return {
      root,
      w,
      set(t: number, lift: number) {
        let before = 0;
        bits.forEach(({ bit, sa, sz }, i) => {
          // the free edge leads, the spine follows
          const u = clamp(t * (1 + lag) - lag * (1 - (i + 1) / strips), 0, 1),
            a = 180 * u * u * (3 - 2 * u),
            dark = 1 - Math.abs(Math.cos((a * Math.PI) / 180));
          const elevation = i ? "" : ` translateZ(${lift}px)`;
          bit.style.transform = `rotateY(${before - a}deg)${elevation}`;
          sa.style.opacity = String(dark * 0.34);
          sz.style.opacity = String(dark * 0.26);
          before = a;
        });
        root.style.opacity = String(Math.min(front ? 1 : t / 0.3, back ? 1 : (1 - t) / 0.3, 1));
      },
    };
  }

  let turning: Turn | null = null;
  function begin(to: number): Turn {
    const from = at,
      ltr = to > from !== look.rtl,
      A = spreads[ltr ? from : to],
      B = spreads[ltr ? to : from];
    const many = view() === "two" ? Math.min(4, Math.abs(to - from)) : 1;
    const near = size(A.right || A.left),
      sheets: ReturnType<typeof sheet>[] = [];
    for (let i = 0; i < many; i++) sheets.push(sheet(i ? null : A.right, i < many - 1 ? null : B.left, near));
    const under = [...laid(A.left, "left"), ...laid(B.right, "right")],
      cast = el("i", "cast");
    cast.style.cssText = `width:${near.w * 2}px;height:${near.h}px;top:${-near.h / 2}px;left:${-near.w}px`;
    stage.replaceChildren(
      ...pile(spreads[to]).filter(() => A.left && B.right),
      ...under,
      ...(under.length ? [cast] : []),
      ...sheets.map((s) => s.root),
    );
    const move: [number, number] = [shift(A), shift(B)];
    const home = ltr ? 0 : 1;
    turning = {
      idle: false,
      frame: 0,
      late: 0,
      to,
      from,
      t: home,
      home,
      goal: 1 - home,
      many,
      set(t) {
        this.t = t;
        sheets.forEach((s, i) => {
          s.set(clamp(t * (1 + 0.16 * (many - 1)) - 0.16 * i, 0, 1), (many - i) * 0.5);
        });
        cast.style.opacity = String(Math.sin(Math.PI * t) * 0.5);
        stage.style.transform = `perspective(2600px) translateX(${between(...move, t * t * (3 - 2 * t))}px)`;
      },
    };
    turning.set(turning.t);
    return turning;
  }
  function run(turn: Turn, goal: number, ms: number, done: () => void) {
    const from = turn.t,
      start = performance.now();
    turn.idle = false;
    cancelAnimationFrame(turn.frame);
    clearTimeout(turn.late);
    const end = () => {
      cancelAnimationFrame(turn.frame);
      clearTimeout(turn.late);
      if (turning === turn) done();
    };
    const step = (now: number) => {
      const x = clamp((now - start) / ms, 0, 1);
      turn.set(between(from, goal, 1 - (1 - x) ** 1.7));
      if (x < 1) turn.frame = requestAnimationFrame(step);
      else end();
    };
    turn.frame = requestAnimationFrame(step);
    turn.late = window.setTimeout(end, ms + 300); // also when the tab is in the background
  }
  // Ends the turn at once: a quick next press must not wait.
  function settle() {
    if (!turning) return;
    cancelAnimationFrame(turning.frame);
    clearTimeout(turning.late);
    turning = null;

    rest();
  }
  function arrive(turn: Turn) {
    at = turn.to;
    run(turn, turn.goal, (560 + 90 * (turn.many - 1)) * Math.max(0.35, Math.abs(turn.goal - turn.t)), () => {
      turning = null;
      rest();
    });
    moved();
  }
  const letGo = (turn: Turn) =>
    run(turn, turn.home, 260, () => {
      turning = null;
      rest();
    });
  function go(to: number) {
    if (!count) return;
    if (view() === "strip") {
      goPage(to);
      return;
    }

    if (to >= spreads.length) return theEnd();
    if (ended) return leaveEnd();
    zoom(1);
    if (turning?.idle && turning.to === to) return arrive(turning); // its corner was up already
    settle();
    if (to < 0 || to === at) return;
    if (!calm.matches) return arrive(begin(to));
    at = to;
    rest();
    moved();
  }
  const step = (d: number) => go(at + d);
  const sharpen = () => pages?.sharpen?.(root);
  // Where something on the desk will be once the zoom has moved into place.
  function settled(rect: DOMRect) {
    const now = new DOMMatrix(getComputedStyle($("read-lens")).transform);
    const r = desk.getBoundingClientRect();
    const k = lens.z / now.a;
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    return new DOMRect(
      x + lens.x + k * (rect.x - x - now.e),
      y + lens.y + k * (rect.y - y - now.f),
      rect.width * k,
      rect.height * k,
    );
  }
  const toRight = () => (look.rtl ? -1 : 1); // what the right-hand side means
  function zoom(z: number, cx = innerWidth / 2, cy = innerHeight / 2, soft = true) {
    z = clamp(z, 1, 5);
    if (z === 1 && lens.z === 1) return;
    const r = desk.getBoundingClientRect(),
      px = cx - r.left - r.width / 2,
      py = cy - r.top - r.height / 2;
    lens.x = px - ((px - lens.x) * z) / lens.z;
    lens.y = py - ((py - lens.y) * z) / lens.z;
    lens.z = z;
    if (z > 1) settle();
    aim(soft);
  }
  function aim(soft: boolean) {
    const mx = (desk.clientWidth / 2) * (lens.z - 1),
      my = (desk.clientHeight / 2) * (lens.z - 1);
    lens.x = clamp(lens.x, -mx, mx);
    lens.y = clamp(lens.y, -my, my);
    $("read-lens").style.transition =
      soft && !calm.matches ? "transform .32s cubic-bezier(.2,.8,.3,1)" : "none";
    $("read-lens").style.transform =
      lens.z === 1 ? "" : `translate(${lens.x}px,${lens.y}px) scale(${lens.z})`;
    $("screen-read").classList.toggle("near", lens.z > 1);
    sharpen();
  }
  let distance = 0,
    lastWheel = -Infinity,
    lastTurn = -Infinity;
  function wheelPage(e: WheelEvent) {
    if (!e.deltaY || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
    e.preventDefault();
    const now = performance.now();
    if (now - lastWheel > 160) distance = 0;
    lastWheel = now;
    if (now - lastTurn < 350) return;
    const pixelsPerUnit = e.deltaMode === 2 ? desk.clientHeight : 1;
    distance += e.deltaY * (e.deltaMode === 1 ? 20 : pixelsPerUnit);
    if (Math.abs(distance) >= 40) {
      lastTurn = now;
      step(Math.sign(distance));
      distance = 0;
    }
  }
  onDesk("wheel", (e) => {
    if (!count || (text && e.ctrlKey)) return;
    if (!e.ctrlKey && lens.z === 1) return wheelPage(e);
    e.preventDefault();
    if (e.ctrlKey) return zoom(lens.z * Math.exp(-e.deltaY / 180), e.clientX, e.clientY, false);
    lens.x -= e.deltaX;
    lens.y -= e.deltaY;
    aim(false);
  });

  /* ---------- Fingers and mouse ---------- */
  // Drag a page to turn it, press a side to turn, the middle for the controls, twice to zoom.
  const down = new Map<number, PointerEvent>();
  let grab: Grab | null = null,
    tapped = 0,
    tapTimer = 0;
  const zone = (x: number, mouse: boolean) => {
    if (wordy && mouse && lens.z === 1) {
      const r = desk.getBoundingClientRect();
      if (x < r.left + r.width * 0.1) return -1;
      return x > r.right - r.width * 0.1 ? 1 : 0;
    }
    const r = desk.getBoundingClientRect(),
      f = (x - r.left) / r.width;
    if (f < 0.33) return -1;
    return f > 0.67 ? 1 : 0;
  };
  const reach = () => Math.min(desk.clientWidth * 0.8, size(spreads[at].right || spreads[at].left).w * 1.7);
  onDesk("pointerdown", (e) => {
    if (
      !count ||
      e
        .composedPath()
        .some(
          (el) =>
            el instanceof Element &&
            el.matches(
              e.pointerType === "mouse"
                ? ".flow,.line,.noted,a,button:not(.picture)"
                : ".noted,a,button:not(.picture),.flow img",
            ),
        ) ||
      e.button
    )
      return;
    closeNote();

    getSelection()?.removeAllRanges();
    down.set(e.pointerId, e);
    try {
      desk.setPointerCapture(e.pointerId);
    } catch {
      /* the finger is gone already */
    }
    if (down.size === 2) {
      if (grab?.turn) letGo(grab.turn);
      const [a, b] = [...down.values()];
      grab = {
        x: 0,
        y: 0,
        lx: 0,
        ly: 0,
        t: 0,
        at: 0,
        pinch: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY),
        z: lens.z,
      };
    } else if (down.size === 1)
      grab = {
        t: 0,
        z: 1,
        x: e.clientX,
        y: e.clientY,
        at: performance.now(),
        lx: lens.x,
        ly: lens.y,
        picture: (e.target as Element).closest<HTMLElement>(".picture"),
      };
  });
  onDesk("pointermove", (e) => {
    if (!count) return;
    if (!down.has(e.pointerId)) {
      if (
        e.pointerType === "mouse" &&
        !e.composedPath().some((node) => node instanceof Element && node.matches("a,button,.flow img"))
      )
        peek(e.clientX);
      return;
    }
    down.set(e.pointerId, e);
    if (!grab) return;
    if (grab.pinch) return movePinch(grab, grab.pinch);
    moveDrag(e, grab);
  });
  function movePinch(gesture: Grab, initialDistance: number) {
    if (down.size < 2) return;
    const [a, b] = [...down.values()];
    const scale = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY) / initialDistance;
    if (text) gesture.wider = scale;
    else zoom(gesture.z * scale, (a.clientX + b.clientX) / 2, (a.clientY + b.clientY) / 2, false);
  }
  function moveDrag(e: PointerEvent, gesture: Grab) {
    const dx = e.clientX - gesture.x,
      dy = e.clientY - gesture.y;
    if (!gesture.moving && Math.hypot(dx, dy) < 8) return;
    gesture.moving = true;
    if (lens.z > 1) {
      lens.x = gesture.lx + dx;
      lens.y = gesture.ly + dy;
      return aim(false);
    }
    if (!gesture.turn && !gesture.none) {
      const to = at + (dx < 0 ? toRight() : -toRight());
      prepareDrag(e, gesture, to, Math.abs(dy) > Math.abs(dx));
    }
    if (gesture.turn) gesture.turn.set(clamp(gesture.t - (e.clientX - gesture.x) / reach(), 0, 1));
  }
  function prepareDrag(e: PointerEvent, gesture: Grab, to: number, vertical: boolean) {
    if (vertical || to < 0 || to >= spreads.length || calm.matches || ended) {
      gesture.none = { to };
      return;
    }
    if (!(turning?.idle && turning.to === to)) {
      settle();
      turning = begin(to);
    }
    cancelAnimationFrame(turning.frame);
    clearTimeout(turning.late);
    gesture.turn = turning;
    turning.idle = false;
    gesture.x = e.clientX;
    gesture.t = turning.t;
  }
  function up(e: PointerEvent) {
    if (!down.delete(e.pointerId)) return;
    const g = grab;
    if (down.size) return;
    grab = null;
    // In a text, two fingers change the letters.
    if (g?.wider) return resize(2 * pinchDirection(g.wider));
    if (!g || g.pinch) return releaseZoom();
    if (g.turn) return finishDrag(e, g, g.turn);
    if (g.none) return finishSwipe(e, g, g.none.to);
    tap(e, g);
  }
  function releaseZoom() {
    if (lens.z < 1.08) zoom(1);
  }
  function finishSwipe(e: PointerEvent, g: Grab, target: number) {
    const dx = Math.abs(e.clientX - g.x);
    if (dx > 50 && dx > Math.abs(e.clientY - g.y) && e.type !== "pointercancel") go(target);
  }
  function finishDrag(e: PointerEvent, g: Grab, turn: Turn) {
    if (turning !== turn) return;
    const far = Math.abs(turn.t - turn.home);
    const quick = performance.now() - g.at < 280;
    if (e.type !== "pointercancel" && (far > 0.4 || (quick && far > 0.04))) arrive(turn);
    else letGo(turn);
  }
  async function openPicture(place: HTMLElement) {
    try {
      const url = await pages.picture?.(place);
      if (url && !signal.aborted) viewer.open(url);
    } catch {
      if (!signal.aborted) notify(tr("Unable to draw page"));
    }
  }
  // On the desk a press can also be the start of a drag, so tap() decides. Elsewhere, and from
  // the keyboard (detail is 0), it is a click.
  root.addEventListener(
    "click",
    (e) => {
      const place = (e.target as Element).closest<HTMLElement>(".picture");
      if (place && !(e.detail && desk.contains(place))) void openPicture(place);
    },
    { signal },
  );
  function tap(e: PointerEvent, g: Grab) {
    if (g.moving || e.type === "pointercancel" || !getSelection()?.isCollapsed) return;
    if (g.picture) return void openPicture(g.picture);
    const side = lens.z > 1 ? 0 : zone(e.clientX, e.pointerType === "mouse");
    if (side) return step(side * toRight());
    if (!text && performance.now() - tapped < 300) {
      clearTimeout(tapTimer);
      tapped = 0;
      return lens.z > 1 ? zoom(1) : zoom(2.4, e.clientX, e.clientY);
    }
    tapped = performance.now();
    if (e.pointerType !== "mouse")
      tapTimer = window.setTimeout(() => bars($("screen-read").classList.contains("quiet"), true), 300);
  }
  onDesk("pointerup", up);
  onDesk("pointercancel", up);
  // The corner of the page comes up a little when you point at a side.
  function previewSide(x: number) {
    const selecting = !getSelection()?.isCollapsed;
    const inactive = lens.z > 1 || ended || calm.matches || !$("read-note").hidden || selecting;
    return inactive ? 0 : zone(x, true);
  }
  function showCursor(side: number) {
    const resting = wordy ? "" : "zoom-in";
    const cursor = side ? "pointer" : resting;
    desk.style.cursor = lens.z > 1 ? "grab" : cursor;
  }
  function peek(x: number) {
    const side = previewSide(x);
    const to = at + side * toRight();
    showCursor(side);
    if (turning && !turning.idle) return;
    if (!side || to < 0 || to >= spreads.length) {
      if (turning) letGo(turning);
      return;
    }
    if (turning?.to === to) return;
    settle();
    const turn = begin(to);
    run(turn, between(turn.home, turn.goal, 0.1), 260, () => {});
    turn.idle = true;
  }
  onDesk("pointerleave", () => {
    if (turning?.idle) letGo(turning);
  });

  function bars(visible: boolean, stay = false) {
    clearTimeout(idle);
    root.classList.toggle("quiet", !visible);
    if (visible && !stay && !drawer.isOpen())
      idle = window.setTimeout(() => {
        if (root.querySelector(".rd-bar:hover,.rd-bar :focus-visible")) bars(true);
        else bars(false);
      }, 4000);
  }
  // A background chapter or font measurement must not replace a focused
  // control between pointerdown and click.
  const options = settingsMenu($("read-how"), signal);
  const drawer = optionsDrawer(root, () => bars(true), signal);
  let controlState = "";
  function sentence() {
    const v = ["two", "one", "strip"].indexOf(view());
    const state = JSON.stringify([v, text, look]);
    if (controlState === state) return;
    controlState = state;
    const how = $("read-how");
    options.close();
    const rows: Option[] = [];
    const word = (kind: string, label: string, list: string[], index: number, set: (n: number) => void) => {
      const select = (n: number) => {
        set(n);
        rebuild();
      };
      rows.push({ kind, label, list, index, select });
      return options.button(label, list, index, select);
    };
    how.replaceChildren(
      word("layout", tr("Layout"), modes, v, (n) => {
        look.view = n;
      }),
    );
    // A phone starts with one page, so its drawer does too.
    const order = [1, 0, 2];
    const layout = rows[0];
    rows[0] = {
      ...layout,
      list: [modes[1], modes[0], tr("Long strip")],
      index: order[v],
      select: (n) => layout.select(order[n]),
    };
    if (text) {
      how.append(
        tr(" in "),
        word(
          "size",
          tr("Font size"),
          sizes.map((px) => `${px}px`),
          look.size - smallest,
          (n) => {
            look.size = sizes[n];
          },
        ),
        language === "en" ? " " : " · ",
        word("font", tr("Font"), ["Literata", tr("System"), "Atkinson", tr("Publisher")], look.face, (n) => {
          look.face = n;
        }),
      );
      // The ruler shows bare numbers.
      rows[1] = { ...rows[1], label: tr("Size"), list: sizes.map(String) };
    } else if (v !== 2)
      how.append(
        tr(" at a time, "),
        word(
          "direction",
          tr("Direction"),
          [tr("left to right"), tr("right to left")],
          Number(look.rtl),
          (n) => {
            look.rtl = !!n;
          },
        ),
      );
    if (wordy) {
      // White is left out for a PDF: it would look the same as its own paper.
      const skipped = text ? 0 : 1;
      const names = [tr("white"), tr("cream"), tr("black"), tr("publisher")].slice(skipped);
      how.append(
        tr(", on "),
        word("paper", tr("Paper"), names, look.paper - skipped, (n) => {
          look.paper = n + skipped;
        }),
        tr(" paper."),
      );
    } else if (v !== 2) how.append(".");
    drawer.show(how.textContent ?? "", tr("Reading options"), rows);
    slide.style.direction = $("read-line").dataset.dir = look.rtl && v !== 2 ? "rtl" : "ltr";
    try {
      localStorage.setItem(key, JSON.stringify(look));
    } catch {}
  }
  function resize(d: number) {
    if (!text || !d) return;
    look.size = clamp(look.size + d, smallest, largest);
    rebuild();
  }
  function ink() {
    const n = Number(slide.value);
    const label = `${tr("Page")} ${n + 1} ${tr("of")} ${count}`;
    $("read-where").textContent = label;
    slide.setAttribute("aria-valuetext", label);
    element<SVGPathElement>(root, ".inked").style.strokeDashoffset = String(1 - n / Math.max(1, count - 1));
  }
  function tell() {
    if (!opened) return;
    slide.max = String(count - 1);
    slide.value = String(first());
    ink();
    if (first() !== last())
      $("read-where").textContent =
        `${tr("Pages")} ${first() + 1} ${tr("and")} ${last() + 1} ${tr("of")} ${count}`;
    const marked = marks.some((m) => !lined(m) && shown().includes(pages.find(m.locator)));
    $("read-mark").setAttribute("aria-pressed", String(marked));
    $("read-mark").setAttribute("aria-label", marked ? tr("Remove the bookmark") : tr("Bookmark this page"));
    $("read-dots").replaceChildren(
      ...marks.map((m) => {
        const dot = el("i");
        const f = pages.find(m.locator) / Math.max(1, count - 1);
        dot.style.left = `${100 * (slide.style.direction === "rtl" ? 1 - f : f)}%`;
        return dot;
      }),
    );
  }
  function preview() {
    const indices = spreads.slice(Math.max(0, at - 1), at + 3).flatMap((s) => shown(s));
    const nearby = spreads.slice(Math.max(0, at - 1), at + 2).flatMap((s) => shown(s));
    if (view() !== "strip")
      pages.preview?.(indices, nearby, {
        w: desk.clientWidth / (view() === "two" ? 2 : 1),
        h: desk.clientHeight,
      });
    else pages.preview?.(indices, indices, { w: Math.min(strip.clientWidth, 820), h: Infinity });
  }
  function moved() {
    anchor = pages.locate(first());
    closeNote();
    tell();
    preview();
    save.schedule(anchor, pages.percent(last()));
  }
  function goPage(n: number) {
    if (n >= count) return theEnd();
    if (n < 0) return;
    leaveEnd();
    if (view() !== "strip") return go(holding(n));
    strip.scrollTop = (strip.children[n] as HTMLElement).offsetTop - 60;
    if (at !== n) {
      at = n;
      drawStrip();
      moved();
    }
  }
  let painted = new Set<number>();
  function drawStrip() {
    const start = Math.max(0, at - 1),
      stop = Math.min(count, at + 3);
    for (const n of painted)
      if (n < start || n >= stop) {
        strip.children[n]?.replaceChildren();
        painted.delete(n);
      }
    for (let n = start; n < stop; n++)
      if (!painted.has(n)) {
        const place = strip.children[n] as HTMLElement;
        const dim = { w: place.clientWidth, h: place.clientHeight };
        const box = pages.page(n, dim, marks);
        box.style.cssText = "width:100%;height:100%";
        place.replaceChildren(box);
        painted.add(n);
      }
  }
  function unroll() {
    painted = new Set();
    const nodes = Array.from({ length: count }, (_, n) => {
      const place = el("div", "pg");
      place.style.width = `${text ? paper.w : Math.min(820, strip.clientWidth)}px`;
      place.style.aspectRatio = String(text ? paper.w / paper.h : pages.ratio(n));
      return place;
    });
    const finish = el("button", "pill", tr("Finish"));
    finish.onclick = theEnd;
    strip.replaceChildren(...nodes, el("div", "strip-end", finish));
    strip.scrollTop = nodes[at].offsetTop - 60;
    drawStrip();
  }
  strip.addEventListener(
    "scroll",
    () => {
      sharpen();
      if (!opened || view() !== "strip" || ended) return;
      let lo = 0,
        hi = count - 1;
      const y = strip.scrollTop + strip.clientHeight / 2;
      while (lo < hi) {
        const mid = Math.ceil((lo + hi) / 2);
        if ((strip.children[mid] as HTMLElement).offsetTop <= y) lo = mid;
        else hi = mid - 1;
      }
      if (lo !== at) {
        at = lo;
        drawStrip();
        moved();
      }
    },
    { signal },
  );
  function redraw() {
    if (!count || signal.aborted) return;
    settle();
    tell();
    if (view() === "strip") unroll();
    else rest();
  }
  function paperSize(long: boolean): Size {
    const h = Math.max(80, long ? innerHeight - 120 : desk.clientHeight);
    const columns = view() === "two" ? 2 : 1;
    const availableWidth = long ? innerWidth : desk.clientWidth / columns;
    return {
      w: Math.max(80, Math.floor(Math.min(availableWidth, 960))),
      h,
    };
  }
  function dress() {
    // On its own paper, a PDF keeps the colors of the app around it.
    if (text || (wordy && look.paper !== 3)) root.dataset.paper = papers[look.paper];
    else delete root.dataset.paper;
  }
  function rebuild() {
    if (!pages || signal.aborted) return;
    reflowing = false;
    zoom(1);
    settle();
    const long = view() === "strip";
    root.classList.toggle("long", long);
    desk.hidden = long;
    strip.hidden = !long;
    root.classList.toggle("texts", text);
    root.classList.toggle("wordy", wordy);
    $("read-toc").hidden = !text && !outline.length;
    dress();
    paper = paperSize(long);
    const families = ["Literata,Georgia,serif", "system-ui", "Atkinson,Georgia,serif", "Georgia,serif"];
    const face = families[look.face];
    pages.layout(paper, `${look.size}px/1.5 ${face}`, anchor, {
      family: look.face === 3,
      paper: papers[look.paper],
    });
    count = pages.count;
    if (!count) throw new Error(tr("There are no pages in this book."));
    plan();
    at = Math.max(0, holding(pages.find(anchor)));
    sentence();
    if (!long) strip.replaceChildren();
    else stage.replaceChildren();
    redraw();
    preview();
    arrived();
  }
  const current = () => (view() === "strip" ? strip.children[at] : stage);
  // The saved page is there when its number is final and its picture is drawn, or cannot be.
  let leaving = false;
  function arrived() {
    if (leaving || !count || reflowing || signal.aborted || pages.counted === false) return;
    if (goalPage) {
      anchor = pages.locate(clamp(goalPage, 1, count) - 1);
      goalPage = 0;
      return rebuild();
    }
    if (current().querySelector(".coming:not(:has(.lost))")) return;
    leaving = true;
    drawn.disconnect();
    opening.finish(() => {
      opened = true;
      for (const control of controls) control.inert = false;
      root.classList.remove("empty");
      $("read-title").textContent = bookInfo.title;
      tell();
      bars(true);
      return [...current().querySelectorAll(".pg")].at(-1)?.getBoundingClientRect();
    });
  }
  const drawn = new MutationObserver(arrived);
  drawn.observe(root, { subtree: true, childList: true, attributes: true, attributeFilter: ["class"] });
  signal.addEventListener("abort", () => drawn.disconnect());
  // Drawing the pages again between the press and the release would lose a click on a link.
  let pressed = false;
  for (const event of ["pointerdown", "pointermove", "pointerup", "pointercancel"] as const)
    window.addEventListener(
      event,
      (e) => {
        pressed = e.buttons === 1;
      },
      { signal, capture: true },
    );
  function reflow() {
    if (signal.aborted) return;
    clearTimeout(layoutTimer);
    reflowing = true;
    const busy = () => pressed || (turning && !turning.idle);
    layoutTimer = window.setTimeout(() => (busy() ? reflow() : rebuild()), 100);
  }
  function theEnd() {
    if (ended || !count) return;
    settle();
    zoom(1);
    drawer.close();
    bars(true, true);
    ended = true;
    root.classList.add("over");
    $("read-end").hidden = false;

    $("read-again").focus();
    save.schedule(pages.locate(last()), 1);
    if (bookInfo.series_id) void nextBook();
  }
  async function nextBook() {
    const path = `/library/books?series_id=${bookInfo.series_id}&sort=series&limit=200`;
    const list = await queryClient
      .fetchQuery({ queryKey: [path], queryFn: () => api<Schema["BookList"]>(path) })
      .catch(() => null);
    const next = list?.items.find((b) => b.series_index > bookInfo.series_index);
    if (!next || !ended || signal.aborted) return;
    const read = () => navigate(next.id);
    const pill = element<HTMLButtonElement>($("read-end"), ".pill");
    element(pill, "span").textContent = tr("Read the next one");
    pill.onclick = read;
    const btn = el("button");
    if (next.cover_url) {
      const img = el("img", "cover");
      img.src = next.cover_url;
      img.alt = "";
      img.width = 150;
      btn.append(img);
    }
    btn.append(
      el("span", "about-book", el("b", "", next.title), el("small", "", tr("Number ") + next.series_index)),
    );
    btn.onclick = read;
    $("read-next").replaceChildren(el("li", "", btn));
    if (!calm.matches)
      btn.animate(
        [
          { opacity: 0, transform: "translateY(24px) rotate(-5deg)" },
          { opacity: 1, transform: "none" },
        ],
        { duration: 430, easing: "ease-out" },
      );
  }
  function leaveEnd() {
    ended = false;
    root.classList.remove("over");
    $("read-end").hidden = true;
  }
  element<HTMLButtonElement>($("read-end"), ".pill").onclick = back;
  $("read-again").onclick = () => {
    leaveEnd();
    goPage(0);
  };
  $("read-close").onclick = leaveEnd;
  $("read-back").onclick = back;
  $("read-left").onclick = () => step(view() === "strip" ? -1 : -toRight());
  $("read-right").onclick = () => step(view() === "strip" ? 1 : toRight());
  $("read-full").hidden = !document.fullscreenEnabled;
  $("read-full").onclick = () => {
    void (document.fullscreenElement ? document.exitFullscreen() : root.requestFullscreen()).catch(() =>
      notify(tr("Full screen is unavailable.")),
    );
  };
  const toc = $("toc") as HTMLDialogElement;
  $("toc-close").onclick = () => toc.close();
  function addChapterProgress(
    button: HTMLButtonElement,
    sections: number,
    pageCount: number,
    page: number,
    state: string,
  ) {
    const length = Math.max(1, pageCount);
    const meter = el("progress");
    meter.max = length;
    meter.value = Math.min(length, Math.max(0, first() - page + 1));
    meter.setAttribute("aria-label", tr("Chapter progress"));
    const sectionLabel = tr(sections === 1 ? "section" : "sections");
    const progressLabel = state ? " · " + state : "";
    const label = sections ? `${sections} ${sectionLabel}${progressLabel}` : `${tr("Page")} ${page + 1}`;
    button.append(meter, el("small", "", label));
  }
  function mapButton(
    entry: Contents[number],
    chapter: boolean,
    state: "Here" | "Passed" | "Ahead",
    selected: boolean,
  ) {
    const button = el(
      "button",
      chapter ? "chapter" : "section",
      el("span", "", entry.name),
      el("small", "", state === "Here" ? tr("Here") : `p. ${entry.page + 1}`),
    );
    button.dataset.state = state;
    if (selected) button.setAttribute("aria-current", "location");
    button.onclick = () => {
      toc.close();
      goPage(entry.page);
    };
    return button;
  }
  $("read-toc").onclick = () => {
    const entries = text ? pages.contents || [] : outline;
    if (!entries.length) return;
    const visible = last();
    const current = text
      ? entries.findLastIndex((entry) => entry.page <= visible)
      : currentBookmark(entries, visible);
    const list = $("toc-list");
    list.replaceChildren();
    let group = el("li");
    for (const [index, entry] of entries.entries()) {
      const chapter = !entry.depth || index === 0;
      const end = chapter ? chapterEnd(entries, index) : index + 1;
      const state = chapterState(index, current, end, text ? index < current : entry.page <= visible);
      if (chapter) {
        group = el("li");
        list.append(group);
      }
      const button = mapButton(entry, chapter, state, index === current);
      if (chapter) {
        const stop = text ? (entries[end]?.page ?? count) : entry.stop;
        if (stop !== undefined) {
          addChapterProgress(
            button,
            end - index - 1,
            stop - entry.page,
            entry.page,
            state === "Here" ? "" : tr(state),
          );
        }
      } else {
        button.style.setProperty("--depth", String(Math.min(entry.depth, 4)));
      }
      group.append(button);
    }
    toc.showModal();
    list.querySelector("[aria-current]")?.scrollIntoView({ block: "center" });
  };
  slide.oninput = ink;
  slide.onchange = () => goPage(Number(slide.value));
  root.addEventListener("pointermove", () => bars(true), { signal });
  root.addEventListener("focusin", () => bars(true), { signal });
  window.addEventListener("resize", reflow, { signal });
  // The strip has only the zoom of the browser: a pinch on a touchpad or a touch screen.
  for (const event of ["resize", "scroll"])
    window.visualViewport?.addEventListener(event, sharpen, { signal });
  window.addEventListener(
    "keydown",
    (e) => {
      if (!opened && e.key === "Escape" && !document.querySelector("dialog[open]")) return back();
      if (
        !opened ||
        e.ctrlKey ||
        e.altKey ||
        e.metaKey ||
        document.querySelector("dialog[open]") ||
        (e.target as Element).closest("input,textarea")
      )
        return;
      const adjust = (d: number) => (text ? resize(d) : zoom(lens.z * 1.5 ** d));
      const commands: Record<string, () => void> = {
        ArrowLeft: () => $("read-left").click(),
        ArrowRight: () => $("read-right").click(),
        Home: () => goPage(0),
        End: () => goPage(count - 1),
        b: () => $("read-mark").click(),
        f: () => $("read-full").click(),
        c: () => {
          if (!$("read-toc").hidden) $("read-toc").click();
        },
        "+": () => adjust(1),
        "=": () => adjust(1),
        "-": () => adjust(-1),
        "0": () => zoom(1),
        Escape: () => {
          if (lens.z > 1) zoom(1);
          else if (ended) leaveEnd();
          else back();
        },
      };
      if (view() !== "strip") {
        commands.ArrowUp = commands.PageUp = () => step(-1);
        commands.ArrowDown = commands.PageDown = () => step(1);
        if (!(e.target as Element).closest("button,a")) commands[" "] = () => step(e.shiftKey ? -1 : 1);
      }
      const act = commands[e.key];
      if (Object.hasOwn(commands, e.key) && typeof act === "function") {
        e.preventDefault();
        act();
        bars(true);
      }
    },
    { signal },
  );
  async function openPages(format: string) {
    const file = `${path}/file`;
    if (format === "epub")
      return (await import("./epub")).epub(file, signal, anchor, reflow, goPage, notify, {
        loaded: opening.loaded,
        counted: (part) => {
          if (!opened) opening.counted(part, !!(anchor || goalPage));
        },
      });
    if (format === "pdf") return (await import("./pdf")).pdf(file, signal, reflow, goPage, notify, settled);
    return comic(`${path}/pages`, signal, reflow);
  }

  function restoreLook() {
    Object.assign(look, usual);
    try {
      const stored = JSON.parse(localStorage.getItem(key) || "{}");
      for (const k of ["view", "paper", "face"] as const)
        if (Number.isInteger(stored[k]) && stored[k] >= 0 && stored[k] < (k === "view" ? 3 : 4))
          look[k] = stored[k];
      const letters = namedSizes[stored.size] ?? stored.size;
      if (sizes.includes(letters)) look.size = letters;
      look.rtl = !text && stored.rtl === true;
    } catch {}
  }
  function initializeView(format: string, isText: boolean) {
    text = isText;
    wordy = text || format === "pdf";
    key = text ? "museion-look-text" : `museion-look-${id}`;
    restoreLook();
  }
  async function start() {
    root.classList.add("empty");
    for (const control of controls) control.inert = true;
    $("read-toc").hidden = true;
    $("read-none").hidden = true;
    $("read-title").textContent = tr("Back to the book");
    try {
      const get = <T>(url: string) =>
        queryClient.fetchQuery<T>({ queryKey: [url], queryFn: () => api<T>(url) });
      const [book, place, list] = await Promise.all([
        get<Schema["Book"]>(path),
        get<Schema["Progress"]>(`${path}/progress`).catch((e) => {
          if (e instanceof ApiError && e.status === 404) return null;
          throw e;
        }),
        queryClient.fetchQuery(allPages<Schema["BookmarkList"]>(`${path}/bookmarks?limit=200`)),
      ]);
      if (signal.aborted) return;
      bookInfo = book;
      opening.book(book.title, book.cover_url);
      marks.splice(0, marks.length, ...list.items);
      anchor = goalPage ? "" : goal || place?.locator || "";
      // The paper that was chosen, so that its color does not change on the way.
      initializeView(book.format, book.format === "epub");
      dress();
      pages = await openPages(book.format);
      if (signal.aborted) {
        pages.close();
        return;
      }
      initializeView(book.format, !!pages.text);
      rebuild();
      if (pages.loadContents) {
        const entries = await pages.loadContents().catch(() => []);
        if (signal.aborted) return;
        outline = entries;
        $("read-toc").hidden = !outline.length;
      }
    } catch (error) {
      if (signal.aborted) return;
      opening.fail();
      $("read-none").hidden = false;
      element($("read-none"), "p").textContent =
        error instanceof Error ? error.message : tr("Unable to open this book.");
      element($("read-none"), "button").onclick = () => location.reload();
    }
  }
  void start();
  return () => {
    controller.abort();
    settle();
    for (const timer of [idle, layoutTimer, message, tapTimer]) clearTimeout(timer);
    pages?.close();
    stage.replaceChildren();
    strip.replaceChildren();
  };
}
