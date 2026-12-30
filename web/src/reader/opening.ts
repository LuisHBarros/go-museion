import { tr } from "../i18n";
import { element } from "./pages";

// A book that opens sooner never shows the screen, and one that just misses it does not flash.
const delay = 500;
const least = 400;
// The part of the line for the download. Counting the pages takes longer for most books.
const downloaded = 0.4;

export type Opening = ReturnType<typeof openingScreen>;

// The one screen from the press on "Read" until the saved page shows with its final number.
export function openingScreen(root: HTMLElement, calm: MediaQueryList, signal: AbortSignal) {
  const screen = element(root, "#read-open");
  const book = element(screen, ".opening-book");
  const cover = element<HTMLImageElement>(screen, "img");
  const paper = element(screen, ".opening-paper");
  const say = element(screen, "output");
  let shownAt = 0;
  let done = 0;
  let step = tr("Loading the book…");
  let timer = window.setTimeout(() => {
    screen.hidden = false;
    shownAt = performance.now();
    // A screen reader speaks a change, not what was there when the screen appeared.
    timer = window.setTimeout(() => {
      say.textContent = step;
    }, 50);
  }, delay);
  signal.addEventListener("abort", () => clearTimeout(timer));

  function fill(part: number) {
    done = Math.max(done, Math.min(1, part));
    screen.classList.add("measured");
    screen.style.setProperty("--done", String(done));
  }
  function tell(text: string) {
    if (step === text) return;
    step = text;
    if (say.textContent) say.textContent = text;
  }
  // The cover swings open, and its page grows into the one in the reader. The reader works meanwhile.
  function handOver(target: DOMRect | undefined) {
    screen.classList.add("leaving");
    const leave = () => {
      screen.hidden = true;
    };
    if (calm.matches) return leave();
    const fade = screen.animate(
      { opacity: [1, 0] },
      { duration: 180, delay: book.hidden ? 0 : 520, fill: "forwards" },
    );
    fade.onfinish = leave;
    if (book.hidden || !target?.width) return;
    const from = paper.getBoundingClientRect();
    const fly = { duration: 620, easing: "cubic-bezier(.35,.05,.15,1)", fill: "forwards" } as const;
    cover.animate({ transform: "rotateY(-178deg)" }, fly);
    paper.animate(
      {
        transform: `translate(${target.x - from.x}px,${target.y - from.y}px) scale(${target.width / from.width},${target.height / from.height})`,
      },
      fly,
    );
  }
  return {
    book(title: string, url?: string) {
      element(screen, ".opening-title").textContent = title;
      if (!url) return;
      cover.onload = () => {
        book.hidden = false;
      };
      cover.src = url;
    },
    loaded(part: number) {
      fill(downloaded * part);
    },
    counted(part: number, saved: boolean) {
      tell(saved ? tr("Finding your page…") : tr("Counting the pages…"));
      fill(downloaded + (1 - downloaded) * part);
    },
    // Calls ready when the screen may leave: at once if it never came.
    finish(ready: () => DOMRect | undefined) {
      clearTimeout(timer);
      if (!shownAt) {
        ready();
        return;
      }
      timer = window.setTimeout(() => handOver(ready()), Math.max(0, shownAt + least - performance.now()));
    },
    fail() {
      clearTimeout(timer);
      screen.hidden = true;
    },
  };
}
