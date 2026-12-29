import { el } from "./pages";

// The numbers lie on a drum. One number is this wide, and turns the drum by this angle.
const width = 41;
const angle = Math.PI / 10;
const radius = width / angle;
// From this distance to the middle a number is behind the drum.
const behind = 5;

// The size of the letters: a row of numbers that slides sideways and turns like a drum.
// The number in the middle is the chosen one.
export function ruler(kind: string, list: string[], select: (i: number) => void) {
  const calm = matchMedia("(prefers-reduced-motion:reduce)");
  const track = el("div", "track");
  const inputs = list.map((name, i) => {
    const input = el("input");
    input.type = "radio";
    input.name = `read-${kind}`;
    // A press or an arrow key only turns the drum. The number is taken when it stops.
    input.onchange = () => glide(i);
    track.append(el("label", "", input, el("span", "", name)));
    return input;
  });
  const box = el("div", "ruler", track);
  // The ink line under the chosen number, drawn by hand like the one of the pages.
  box.insertAdjacentHTML(
    "beforeend",
    '<svg viewBox="0 0 34 8" aria-hidden="true"><path pathLength="1" d="M2 4.600C9 2.800 15 5.800 21 4.100c4-1 8-.4 11 .5"/></svg>',
  );
  let chosen = 0;
  let stopping = 0;
  let frame = 0;
  // How many numbers the drum still has to turn when it rolls in.
  let roll = 0;
  // The number that a press or an arrow key turns the drum to.
  let goal: number | undefined;

  // A hidden track, as after the phone is turned on its side, has no middle.
  const middle = () =>
    track.clientWidth ? Math.max(0, Math.min(list.length - 1, Math.round(track.scrollLeft / width))) : chosen;
  function paint() {
    const position = track.scrollLeft / width;
    for (const [i, input] of inputs.entries()) {
      const label = input.parentElement as HTMLElement;
      const away = i - position + roll;
      const far = Math.abs(away);
      const hidden = far >= behind;
      const near = Math.max(0, 1 - far);
      label.style.opacity = hidden ? "0" : String(Math.min(1, 1.25 - far * 0.25));
      label.style.color = near > 0.5 ? "var(--ink)" : "";
      // Not on the label itself: the browser snaps to where the labels are drawn, so
      // one that moves by itself would turn the drum, and change the size.
      if (hidden) label.style.removeProperty("--turn");
      else {
        const x = calm.matches ? 0 : radius * Math.sin(away * angle) - (i - position) * width;
        const turn = calm.matches ? 0 : away * angle;
        const grown = 1 + near * 0.4;
        label.style.setProperty(
          "--turn",
          `translateX(${x}px) perspective(260px) rotateY(${turn}rad) scale(${grown})`,
        );
      }
    }
  }
  function glide(i: number) {
    goal = i;
    track.scrollTo({ left: i * width, behavior: calm.matches ? "auto" : "smooth" });
  }
  track.onpointerdown = () => {
    goal = undefined;
  };
  function stopped(i = middle()) {
    clearTimeout(stopping);
    stopping = 0;
    goal = undefined;
    box.classList.remove("turning");
    inputs[i].checked = true;
    if (i === chosen) return;
    chosen = i;
    select(i);
  }
  track.onscroll = () => {
    // Firefox still tells of a scroll after the drawer is closed.
    if (!track.clientWidth) return;
    paint();
    // Nothing turned if the scroll only follows a size that came from elsewhere.
    if (!stopping && middle() === chosen && Math.abs(track.scrollLeft - chosen * width) < 1) return;
    box.classList.add("turning");
    clearTimeout(stopping);
    stopping = window.setTimeout(() => stopped(), 140);
  };
  // A size from elsewhere, such as a pinch. While the drum turns, the finger is right.
  function show(i: number) {
    if (stopping || i === chosen) return;
    chosen = i;
    inputs[i].checked = true;
    // Hidden, there is nothing to turn: open() goes to the number.
    if (track.clientWidth) glide(i);
  }
  // The drawer opened: only now has the track a width, so only now can it scroll.
  function open() {
    clearTimeout(stopping);
    cancelAnimationFrame(frame);
    stopping = roll = 0;
    goal = undefined;
    track.scrollLeft = chosen * width;
    if (!calm.matches) {
      box.classList.add("turning");
      const start = performance.now();
      const step = (now: number) => {
        const left = 1 - Math.min(1, Math.max(0, now - start) / 700);
        roll = 6 * left ** 3;
        paint();
        if (left) frame = requestAnimationFrame(step);
        else if (!stopping) box.classList.remove("turning");
      };
      frame = requestAnimationFrame(step);
    }
    paint();
  }
  function close() {
    cancelAnimationFrame(frame);
    // Closed before it stopped: the number that was pressed, or is in the middle, counts.
    stopped(goal ?? middle());
  }
  return { box, show, open, close };
}
