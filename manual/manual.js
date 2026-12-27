const root = document.documentElement;
const { home } = document.body.dataset;
const words = JSON.parse(document.body.dataset.words);

// The menu of chapters is open beside the text, and closed above it on a phone.
const chapters = document.querySelector(".chapters");
const wide = matchMedia("(min-width: 900px)");
const fit = () => {
  chapters.open = wide.matches;
};
fit();
wide.addEventListener("change", fit);
// Not scrollIntoView: in Firefox it stops the jump to the section in the address.
const list = chapters.querySelector("nav");
const here = list.querySelector("[aria-current]").offsetTop;
if (here > list.clientHeight * 0.8) list.scrollTop = here - list.clientHeight / 2;

const changeTheme = () => {
  const dark =
    getComputedStyle(root).colorScheme === "dark" ||
    (root.dataset.theme !== "light" && matchMedia("(prefers-color-scheme: dark)").matches);
  root.dataset.theme = dark ? "light" : "dark";
  try {
    localStorage.setItem("theme", root.dataset.theme);
  } catch {}
};
// The page fades from one theme to the other. The pictures of the other theme are not loaded
// yet: fetch those in view first, but do not keep the reader waiting for them.
document.getElementById("theme").onclick = async () => {
  if (!document.startViewTransition || matchMedia("(prefers-reduced-motion: reduce)").matches)
    return changeTheme();
  const coming = [...document.querySelectorAll(".shot")]
    .filter((shot) => {
      const { top, bottom } = shot.getBoundingClientRect();
      return bottom > 0 && top < innerHeight;
    })
    .flatMap((shot) => [...shot.querySelectorAll("img")])
    .map((img) => {
      img.loading = "eager";
      return img.decode().catch(() => {});
    });
  await Promise.race([Promise.all(coming), new Promise((done) => setTimeout(done, 300))]);
  document.startViewTransition(changeTheme);
};

// The chosen language, for the next visit to the front page. The section stays the same.
document.getElementById("languages").onclick = ({ target }) => {
  if (!target.dataset.language) return;
  target.hash = location.hash;
  try {
    localStorage.setItem("museion-language", target.dataset.language);
  } catch {}
};

if (navigator.clipboard)
  for (const pre of document.querySelectorAll(".code pre")) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "copy";
    button.textContent = words.copy;
    button.onclick = async () => {
      await navigator.clipboard.writeText(pre.textContent);
      button.textContent = words.copied;
      setTimeout(() => (button.textContent = words.copy), 1500);
    };
    pre.after(button);
  }

// Search
let index;
const dialog = document.createElement("dialog");
dialog.id = "search";
dialog.setAttribute("aria-label", words.search);
dialog.innerHTML = '<input type="search" autocomplete="off"><ul></ul><p role="status"></p>';
document.body.append(dialog);
const [input, results, message] = dialog.children;
input.placeholder = words.search;
input.setAttribute("aria-label", words.search);

function openSearch() {
  if (dialog.open) return;
  dialog.showModal();
  input.select();
  load().catch(() => {
    message.textContent = words.failed;
  });
}
async function load() {
  index ??= await (await fetch(`${home}search.json`)).json();
  find();
}
// Every word has to be in the page. A title counts more than a heading, and that more than the text.
function score(page, sought) {
  let total = 0;
  for (const word of sought) {
    if (page.title.toLowerCase().includes(word)) total += 10;
    else if (page.headings.some(([, name]) => name.toLowerCase().includes(word))) total += 4;
    else if (page.text.toLowerCase().includes(word)) total += 1;
    else return 0;
  }
  return total;
}
function result(page, sought) {
  const heading = page.headings.find(([, name]) => sought.some((word) => name.toLowerCase().includes(word)));
  const at = page.text.toLowerCase().indexOf(sought[0]);
  const item = document.createElement("li");
  const link = document.createElement("a");
  const title = document.createElement("span");
  const about = document.createElement("small");
  link.href = home + page.url + (heading ? `#${heading[0]}` : "");
  title.textContent = page.title + (heading ? ` › ${heading[1]}` : "");
  const from = at < 30 ? 0 : page.text.indexOf(" ", at - 30) + 1;
  about.textContent = `${page.section} · ${at < 0 ? "" : page.text.slice(from, at + 70)}`;
  link.append(title, about);
  link.onclick = () => dialog.close();
  item.append(link);
  return item;
}
function find() {
  const sought = input.value.toLowerCase().split(/\s+/).filter(Boolean);
  const found = sought.length
    ? index
        .map((page) => [score(page, sought), page])
        .filter(([points]) => points)
        .sort((a, b) => b[0] - a[0])
        .slice(0, 8)
    : [];
  results.replaceChildren(...found.map(([, page]) => result(page, sought)));
  message.textContent = sought.length && !found.length ? words.nothing : "";
}
input.oninput = () => index && find();
dialog.onkeydown = (e) => {
  // The search field would take the first Escape to empty itself.
  if (e.key === "Escape") {
    e.preventDefault();
    dialog.close();
  }
  if (e.key === "Enter" && e.target === input) results.querySelector("a")?.click();
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
  e.preventDefault();
  const stops = [input, ...results.querySelectorAll("a")];
  const next = stops.indexOf(document.activeElement) + (e.key === "ArrowDown" ? 1 : -1);
  stops[(next + stops.length) % stops.length].focus();
};
dialog.onclick = (e) => {
  if (e.target === dialog) dialog.close();
};
document.getElementById("find").onclick = openSearch;
window.addEventListener("keydown", (e) => {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.target.closest("input,textarea")) return;
  e.preventDefault();
  openSearch();
});

// Where the reader is: the strip at the top, and the list beside the text.
const strip = document.querySelector(".where");
const [, label, bar] = strip.children;
const title = document.querySelector("h1");
const parts = [...document.querySelectorAll("article h2")];
const nameOf = (part) => part.textContent.replace(/#$/, "");
let due = false;
function place() {
  due = false;
  const length = root.scrollHeight - innerHeight;
  bar.style.transform = `scaleX(${length > 0 ? Math.min(1, scrollY / length) : 1})`;
  strip.classList.toggle("on", title.getBoundingClientRect().bottom < 0);
  // The last heading above the upper third of the screen, or the last of all at the end.
  const end = scrollY >= length - 2;
  const now = parts.findLast((part) => end || part.getBoundingClientRect().top < innerHeight / 3);
  label.textContent = now ? nameOf(now) : "";
  for (const link of document.querySelectorAll(".contents a"))
    if (link.hash === `#${now?.id}`) link.setAttribute("aria-current", "true");
    else link.removeAttribute("aria-current");
}
const later = () => {
  if (!due) requestAnimationFrame(place);
  due = true;
};
addEventListener("scroll", later, { passive: true });
addEventListener("resize", later);
place();

// Text comes up as it is reached, lists one line after the other, and code is typed.
// Short code takes 24 ms a letter, and none takes over 1.4 s.
function type(code) {
  const text = code.textContent;
  const time = Math.min(1400, text.length * 24);
  const typed = document.createElement("span");
  const rest = document.createElement("span");
  typed.className = "typed";
  rest.className = "untyped";
  rest.textContent = text;
  code.replaceChildren(typed, rest);
  return () =>
    new Promise((done) => {
      const start = performance.now() + 150;
      const step = (now) => {
        const count = Math.max(0, Math.round((text.length * (now - start)) / time));
        typed.textContent = text.slice(0, count);
        rest.textContent = text.slice(count);
        if (count < text.length) return requestAnimationFrame(step);
        code.textContent = text;
        done();
      };
      requestAnimationFrame(step);
    });
}
if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
  const typing = new Map();
  const watch = new IntersectionObserver(
    (entries) => {
      for (const { target, isIntersecting } of entries) {
        if (!isIntersecting) continue;
        watch.unobserve(target);
        target.classList.remove("wait");
        // An answer is typed once its request is.
        let before = Promise.resolve();
        for (const code of target.querySelectorAll("pre code")) before = before.then(typing.get(code));
      }
    },
    { rootMargin: "0px 0px -8% 0px" },
  );
  const blocks = [...document.querySelectorAll("article > *, .steps")].flatMap((block) =>
    block.matches("ul, ol") ? [...block.children] : [block],
  );
  for (const block of blocks) {
    if (block.getBoundingClientRect().top > innerHeight) {
      if (block.matches("li"))
        block.style.setProperty("--turn", Math.min(7, [...block.parentNode.children].indexOf(block)));
      block.classList.add("wait", "moves");
    }
    for (const code of block.querySelectorAll("pre code")) typing.set(code, type(code));
    watch.observe(block);
  }
}
