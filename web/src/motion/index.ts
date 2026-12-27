const calm = matchMedia("(prefers-reduced-motion: reduce)");
const NS = "http://www.w3.org/2000/svg",
  LONG = 66;
const PENCIL = `<g class="pencil"><path d="M1 0 12-4.600H52V4.600H12z" style="fill:#f2b93b"/><path d="M1 0 12-4.600V4.600z" style="fill:#f6e3c0"/><path d="M1 0 5-1.700V1.700z" style="fill:currentColor"/><path d="M12-1.400H52" style="stroke-width:.8;opacity:.5"/><path d="M52-4.800h5v9.600h-5z" style="fill:#c9cdd2"/><path d="M57-4.700h5q4 0 4 4.700t-4 4.700h-5z" style="fill:#ef8f96"/></g>`;
const layerFor = (el: Element) => el.closest("dialog") || document.body;
const ease = (t: number) => (t < 0.5 ? 2 * t * t : 1 - (2 - 2 * t) ** 2 / 2);

function sheet(host: HTMLElement) {
  // a clear sheet over the whole window
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("class", "sheet");
  svg.setAttribute("aria-hidden", "true");
  host.append(svg);
  return svg;
}
// Runs step(0..1) every frame. stop() jumps to the end.
function run(ms: number, step: (t: number) => void, done: () => void) {
  let start: number,
    over = false;
  const finish = () => {
    if (!over) {
      over = true;
      step(1);
      done?.();
    }
  };
  const frame = (now: number) => {
    if (over) return;
    start ??= now;
    const t = (now - start) / ms;
    if (t >= 1) return finish();
    step(Math.max(0, t));
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
  setTimeout(finish, ms + 250); // also when the tab is in the background
  return finish;
}

function hold(svg: SVGSVGElement, erasing = false) {
  svg.insertAdjacentHTML("beforeend", PENCIL);
  const g = svg.querySelector<SVGGElement>(".pencil")!;
  return (x: number, y: number, t: number, lean = 0) => {
    const near = Math.min(1, t * 7, (1 - t) * 7),
      away = (1 - near) * 26; // comes in, and leaves again
    const turn = erasing ? 130 + (1 - Math.min(1, t * 6)) * -180 : -50; // flips over to the eraser
    g.setAttribute(
      "transform",
      `translate(${x + away} ${y - away}) rotate(${turn + lean}) translate(${erasing ? -LONG : 0} 0)`,
    );
    g.style.opacity = String(near);
  };
}

// Draws an SVG path with the tip.
export function draw(path: SVGPathElement, ms = 420) {
  path.style.transition = "none";
  path.style.strokeDasharray = "1";
  if (calm.matches) {
    path.style.strokeDashoffset = "0";
    return () => {};
  }
  path.style.strokeDashoffset = "1";
  const svg = sheet(layerFor(path)),
    move = hold(svg),
    length = path.getTotalLength(),
    m = path.getScreenCTM();
  return run(
    ms,
    (t) => {
      const d = ease(Math.min(1, Math.max(0, (t - 0.14) / 0.72))),
        p = path.getPointAtLength(length * d).matrixTransform(m ?? undefined);
      path.style.strokeDashoffset = String(1 - d);
      move(p.x, p.y, t);
    },
    () => svg.remove(),
  );
}

// Types words letter by letter, as from a keyboard, with a cursor at the end. stop() jumps to the end.
export function type(el: HTMLElement, done?: () => void, ms = 700) {
  const words = el.textContent ?? "",
    letters = [...words],
    line = el.closest("p") || el.parentElement!;
  if (calm.matches || !letters.length) {
    done?.();
    return () => {};
  }
  line.style.minHeight = line.offsetHeight + "px"; // what is below stays still
  el.classList.add("typing");
  let n = 0,
    over = false;
  const finish = () => {
    if (over) return;
    over = true;
    el.textContent = words;
    line.style.minHeight = "";
    setTimeout(() => el.classList.remove("typing"), 900); // the cursor blinks once more and goes
    if (el.isConnected) done?.();
  };
  const key = () => {
    if (over) return;
    if (!el.isConnected || ++n >= letters.length) return finish();
    el.textContent = letters.slice(0, n).join("");
    setTimeout(key, Math.min(60, ms / letters.length) * (0.6 + Math.random() * 0.8));
  };
  key();
  return finish;
}

// Rubs out whatever is inside el, then calls done, which must hide or remove it.
export function erase(el: Element, done: () => void, paper = "var(--panel)") {
  if (calm.matches) {
    done?.();
    return () => {};
  }
  const r = el.getBoundingClientRect(),
    small = r.width < 60;
  const svg = sheet(layerFor(el)),
    ink = getComputedStyle(el).color,
    wide = small ? 13 : 30;
  const passes = Math.max(4, Math.round(r.width / (wide * 0.45))),
    pad = small ? 1 : 4,
    inset = small ? 1 : wide / 2 + 2;
  let d = "";
  for (let i = 0; i <= passes; i++)
    d += `${i ? "L" : "M"}${r.left - pad + ((r.width + pad * 2) * i) / passes} ${i % 2 ? r.top + inset : r.bottom - inset}`;
  svg.innerHTML = `<path d="${d}" pathLength="1" style="fill:none;stroke:${paper};stroke-width:${wide}px;stroke-linejoin:round;stroke-linecap:round;stroke-dasharray:1 2;stroke-dashoffset:1"/>`;
  const path = svg.firstChild as SVGPathElement,
    length = path.getTotalLength(),
    move = hold(svg, true);
  let crumbs = 0;
  return run(
    small ? 640 : Math.min(1300, 560 + r.width * 1.1),
    (t) => {
      const at = Math.min(1, Math.max(0, (t - 0.16) / 0.7)),
        p = path.getPointAtLength(length * at);
      path.style.strokeDashoffset = String(1 - at);
      path.style.opacity = at ? "1" : "0";
      move(p.x, p.y, t, Math.sin(t * 60) * 5);
      if (at > crumbs / (small ? 9 : 26) && at < 1) {
        crumbs++;
        crumb(p.x, p.y, crumbs % 3 ? ink : "#ef8f96", layerFor(el));
      }
    },
    () => {
      done?.();
      svg.remove();
    },
  );
}
function bit(x: number, y: number, size: number, colour: string, host: HTMLElement) {
  const b = document.createElement("i");
  b.className = "bit";
  b.style.cssText = `left:${x}px;top:${y}px;width:${size}px;height:${size * (0.6 + Math.random() * 0.5)}px;background:${colour}`;
  host.append(b);
  return b;
}
function crumb(x: number, y: number, colour: string, host: HTMLElement) {
  const b = bit(x, y, 2.5 + Math.random() * 3, colour, host),
    side = (Math.random() - 0.5) * 44;
  b.animate(
    [
      { transform: "none", opacity: 1 },
      {
        transform: `translate(${side * 0.6}px, ${-6 - Math.random() * 9}px) rotate(90deg)`,
        opacity: 1,
        offset: 0.25,
      },
      { transform: `translate(${side}px, ${46 + Math.random() * 40}px) rotate(300deg)`, opacity: 0 },
    ],
    { duration: 650 + Math.random() * 400, easing: "cubic-bezier(.3,0,.8,.7)" },
  ).onfinish = () => b.remove();
}

// Drops of ink, thrown out from the middle of el.
export function burst(el: Element, colour: string, drops = 12) {
  if (calm.matches) return;
  const r = el.getBoundingClientRect(),
    x = r.left + r.width / 2,
    y = r.top + r.height / 2;
  for (let i = 0; i < drops; i++) {
    const a = (Math.PI * 2 * (i + Math.random() * 0.6)) / drops,
      far = r.width * (0.75 + Math.random() * 0.75),
      b = bit(x, y, 3 + Math.random() * 5, colour, layerFor(el));
    b.style.borderRadius = "50%";
    b.animate(
      [
        { transform: "translate(-50%,-50%) scale(.3)", opacity: 1 },
        {
          transform: `translate(${Math.cos(a) * far}px, ${Math.sin(a) * far}px) scale(1)`,
          opacity: 1,
          offset: 0.6,
        },
        {
          transform: `translate(${Math.cos(a) * far * 1.15}px, ${Math.sin(a) * far * 1.15 + 9}px) scale(0)`,
          opacity: 0,
        },
      ],
      { duration: 520 + Math.random() * 240, easing: "cubic-bezier(.1,.7,.3,1)" },
    ).onfinish = () => b.remove();
  }
}
