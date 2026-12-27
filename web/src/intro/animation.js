// The small ink book: drawn stroke by stroke on arrival, then it turns a page now and
// then. Reaching for a sign-in button makes it flap its covers like wings.
export function animateIntro() {
  const canvas = document.getElementById("ink"),
    g = canvas.getContext("2d");
  const still = matchMedia("(prefers-reduced-motion: reduce)");
  const START = performance.now(),
    TICK = 1000 / 11; // few frames a second, like drawings on paper
  let flying = false,
    lift = 0,
    visible = true,
    last = 0,
    seed = 1;

  const rand = (n) => {
    const x = Math.sin(n * 127.1 + seed * 311.7) * 43758.5453;
    return x - Math.floor(x);
  };
  const bezier = (a, b, c, d, n = 22) =>
    Array.from({ length: n + 1 }, (_, i) => {
      const t = i / n,
        u = 1 - t;
      return [0, 1].map(
        (k) => u * u * u * a[k] + 3 * u * u * t * b[k] + 3 * u * t * t * c[k] + t * t * t * d[k],
      );
    });

  // One brush stroke: a chain of blots whose size and place wander a little.
  function stroke(points, weight, id, amount) {
    const end = points.length * amount;
    for (let i = 0; i < points.length - 1 && i < end; i++) {
      const [x1, y1] = points[i],
        [x2, y2] = points[i + 1],
        steps = Math.ceil(Math.hypot(x2 - x1, y2 - y1) * 1.6);
      const w1 = weight * (0.65 + 0.6 * rand(id * 31 + (i >> 2))),
        w2 = weight * (0.65 + 0.6 * rand(id * 31 + ((i + 1) >> 2)));
      for (let s = 0; s < steps; s++) {
        const t = s / steps,
          wob = (rand(id * 77 + i * 9 + s) - 0.5) * 0.5;
        g.beginPath();
        g.arc(
          x1 + (x2 - x1) * t + wob,
          y1 + (y2 - y1) * t + wob,
          (w1 + (w2 - w1) * t) / 2 + rand(i + s) * 0.22,
          0,
          7,
        );
        g.fill();
      }
    }
  }

  function draw(now) {
    const age = still.matches ? 1e6 : now - START;
    const beat = Math.sin((now / 1000) * 11),
      up = lift * (9 + beat * 15); // height of the outer edges
    g.setTransform(2, 0, 0, 2, 140, 122 - lift * (14 - beat * 5));
    g.clearRect(-90, -90, 180, 180);
    g.fillStyle = getComputedStyle(canvas).color;
    let id = 0;
    const part = () => Math.min(1, Math.max(0, (age - id * 105) / 230));
    const line = (points, weight) => {
      const a = part();
      if (a) stroke(points, weight, id, a);
      id++;
    };

    line(
      [
        [0, -18],
        [0.4, -6],
        [-0.3, 8],
        [0.2, 24],
      ],
      3,
    );
    for (const s of [-1, 1]) {
      const X = 41 - lift * 3;
      line(bezier([0, -18], [s * 11, -29 - up * 0.3], [s * 27, -29 - up * 0.8], [s * X, -23 - up]), 2.6);
      line(bezier([s * X, -23 - up], [s * (X + 1), -8 - up], [s * (X - 1), 6 - up], [s * X, 19 - up], 14), 3);
      line(bezier([s * X, 19 - up], [s * 27, 13 - up * 0.8], [s * 11, 14 - up * 0.3], [0, 24]), 3.4);
      for (const y of [-14, -5, 4])
        line(
          bezier(
            [s * 8, y - 2 - up * 0.16],
            [s * 15, y - 6 - up * 0.35],
            [s * 24, y - 6 - up * 0.6],
            [s * (y === 4 ? 24 : 33), y - 3.5 - up * (y === 4 ? 0.55 : 0.78)],
            10,
          ),
          1.3,
        );
    }
    const cycle = (age - 2600) % 5200; // a page turns, right to left
    if (!still.matches && !flying && lift < 0.05 && age > 2600 && cycle < 1000) {
      const a = Math.PI * (cycle / 1000),
        x = Math.cos(a) * 39,
        h = Math.sin(a) * 25;
      line(bezier([0, -18], [x * 0.3, -24 - h * 0.7], [x * 0.7, -26 - h], [x, -22 - h]), 1.9);
      line(
        [
          [x, -22 - h],
          [x + Math.cos(a) * 1.5, -2 - h],
          [x, 18 - h],
        ],
        2,
      );
      line(bezier([x, 18 - h], [x * 0.7, 14 - h], [x * 0.3, 16 - h * 0.6], [0, 24]), 1.9);
    }
  }

  function loop(now) {
    if (!visible || still.matches) return;
    if (now - last > TICK) {
      last = now;
      seed = (seed % 5) + 1; // five wobbles in turn
      lift += ((flying ? 1 : 0) - lift) * 0.35;
      draw(now);
    }
    requestAnimationFrame(loop);
  }
  const start = () => {
    if (still.matches) draw(performance.now());
    else requestAnimationFrame(loop);
  };
  const view = new IntersectionObserver(([e]) => {
    const was = visible;
    visible = e.isIntersecting;
    if (visible && !was) start();
  });
  view.observe(canvas);
  still.addEventListener("change", start);
  const recolour = () => draw(performance.now());
  const scheme = matchMedia("(prefers-color-scheme: dark)");
  scheme.addEventListener("change", recolour);
  const observer = new MutationObserver(recolour);
  observer.observe(document.documentElement, { attributeFilter: ["data-theme"] });
  start();
  const $ = (id) => document.getElementById(id);
  /* ---------- Scrolling: words ink in, icons draw themselves, the button follows ---------- */
  const calm = matchMedia("(prefers-reduced-motion: reduce)");
  const inked = [...document.querySelectorAll(".ink")].map((el) => {
    el.innerHTML = el.textContent
      .split(" ")
      .map((w) => `<span>${w}</span>`)
      .join(" "); // our own fixed text
    return { el, words: [...el.children] };
  });
  const drawn = [...document.querySelectorAll(".draw")].map((el) => ({ el, path: el.firstElementChild }));
  const clamp = (n) => Math.min(1, Math.max(0, n));
  let queued = false;
  function onScroll() {
    queued = false;
    const h = innerHeight,
      how = (el, from, span) =>
        calm.matches ? 1 : clamp((h * from - el.getBoundingClientRect().top) / (h * span));
    const steps = inked.map(({ el }) => how(el, 0.92, 0.3)),
      lines = drawn.map(({ el }) => how(el, 0.92, 0.32));
    for (const [k, { words }] of inked.entries())
      for (const [i, w] of words.entries())
        w.style.opacity = 0.08 + 0.92 * clamp((steps[k] * (words.length + 5) - i) / 5);
    drawn.forEach(({ path }, k) => {
      path.style.strokeDashoffset = 1 - lines[k];
      path.style.opacity = lines[k] ? 1 : 0;
    });
  }
  const ask = () => {
    if (!queued) {
      queued = true;
      requestAnimationFrame(onScroll);
    }
  };
  addEventListener("scroll", ask, { passive: true });
  addEventListener("resize", ask);
  calm.addEventListener("change", ask);
  onScroll();

  const resting = new Set(); // the big buttons now in view
  const watcher = new IntersectionObserver((entries) => {
    for (const e of entries) resting[e.isIntersecting ? "add" : "delete"](e.target);
    $("float").classList.toggle("on", !resting.size);
    $("float").inert = !!resting.size;
  });
  for (const place of [".hero", ".end"]) watcher.observe(document.querySelector(place + " .pill"));
  const controller = new AbortController();
  for (const event of ["pointerover", "focusin", "pointerout", "focusout"]) {
    document.addEventListener(
      event,
      (e) => {
        if (e.target.closest?.("[data-open]")) flying = event === "pointerover" || event === "focusin";
      },
      { signal: controller.signal },
    );
  }
  return () => {
    visible = false;
    controller.abort();
    observer.disconnect();
    watcher.disconnect();
    view.disconnect();
    still.removeEventListener("change", start);
    scheme.removeEventListener("change", recolour);
    calm.removeEventListener("change", ask);
    removeEventListener("scroll", ask);
    removeEventListener("resize", ask);
  };
}
