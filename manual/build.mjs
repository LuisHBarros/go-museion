// Builds the manual into dist: one folder with an index.html per page, and relative links,
// so that it works under any address. English is at the top, and each other language in a
// folder of its own. It fails on a broken link, a missing picture, a picture without a
// description, and a translation that does not have the code, sections, pictures and links
// of the English chapter.
import { createHash } from "node:crypto";
import { cpSync, existsSync, globSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { Marked } from "marked";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const repository = "https://github.com/LuisHBarros/go-museion/blob/master/";
const languages = ["en", "pt", "es"];
// OUT=dist-x builds beside a build that is in use.
const dist = path.join(root, "manual", path.basename(process.env.OUT ?? "dist"));
const problems = [];
// Everything that is copied as it is: from the repository to dist.
const copies = new Map([
  ["web/src/styles/tokens.css", "tokens.css"],
  ["web/public/belleza.woff2", "belleza.woff2"],
  ["web/public/favicon.svg", "favicon.svg"],
  ["manual/base.css", "base.css"],
  ["manual/manual.js", "manual.js"],
]);

const escapeHTML = (text) =>
  text.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const element = (tag, html) => `<${tag}>${html}</${tag}>`;
const plain = (html) =>
  html
    .replace(/<[^<>]+>/g, "")
    .replace(
      /&(lt|gt|quot|#39|amp);/g,
      (_, name) => ({ lt: "<", gt: ">", quot: '"', "#39": "'", amp: "&" })[name],
    );

// The same ids as on GitHub, where the files of docs/reference are read too.
function slugger() {
  const seen = new Map();
  return (text) => {
    const slug = text
      .toLowerCase()
      .trim()
      .replace(/[^\p{L}\p{N}\s_-]/gu, "")
      .replace(/\s/g, "-");
    const count = seen.get(slug) ?? 0;
    seen.set(slug, count + 1);
    return count ? `${slug}-${count}` : slug;
  };
}

const json = (file) => JSON.parse(readFileSync(path.join(root, "manual/content", file), "utf8"));
// The folder of a language stands where that of English does.
const inEnglish = (file) => file.replace(/^manual\/content\/[a-z]+\//, "manual/content/en/");

// The sections and pages of one language, in reading order. A page without a translation,
// as all of the reference, is there in English. Files go by the name of the English one.
function site(lang) {
  const words = json(`${lang}/words.json`);
  const home = lang === "en" ? "" : `${lang}/`;
  const pages = [];
  const sections = json("en/chapters.json").map((section) => {
    let number = 0;
    const own = { ...section, title: words.titles[section.title], path: home + section.path };
    own.groups = section.groups.map((group) => ({
      title: words.titles[group.title],
      pages: group.pages.map((name) => {
        const file = `${section.folder}/${name}.md`;
        const translation = file.replace("manual/content/en/", `manual/content/${lang}/`);
        const translated = translation !== file && existsSync(path.join(root, translation));
        const first = name === "index" || name === "README";
        const page = {
          file,
          source: translated ? translation : file,
          lang: translated ? lang : "en",
          section: own,
          number: ++number,
          url: own.path + (first ? "" : `${name}/`),
        };
        pages.push(page);
        return page;
      }),
    }));
    return own;
  });
  return { lang, words, home, sections, pages, pageOf: new Map(pages.map((page) => [page.file, page])) };
}
const sites = languages.map(site);
const [english] = sites;

function render(page, { pageOf, words }) {
  const up = "../".repeat(page.url.split("/").length - 1) || "./";
  const slug = slugger();
  // A translated section keeps the English address, so that a link fits every language.
  const original = page.lang === "en" ? undefined : english.pageOf.get(page.file);
  page.up = up;
  page.headings = [];
  page.links = [];
  // What a translation has in common with the English page.
  page.same = { sections: [], code: [], pictures: [], links: [] };
  const fail = (message) => problems.push(`${page.source}: ${message}`);
  const resolve = (target) => inEnglish(path.posix.join(path.posix.dirname(page.source), target));

  function link(href) {
    page.same.links.push(href);
    if (/^(https?:|mailto:)/.test(href)) return href;
    const [target, anchor] = href.split("#");
    const file = target ? resolve(target) : page.file;
    const to = pageOf.get(file);
    const hash = anchor ? `#${anchor}` : "";
    if (to) {
      page.links.push({ to, anchor });
      return up + to.url + hash;
    }
    if (!existsSync(path.join(root, file))) fail(`broken link ${href}`);
    return repository + file + hash;
  }

  // shot.light.png is shown with its shot.dark.png, each in its own mode.
  function picture(href, alt, caption) {
    const file = resolve(href);
    page.same.pictures.push(href);
    if (!alt) fail(`${href} has no description`);
    if (!existsSync(path.join(root, file))) {
      fail(`missing picture ${href}`);
      return "";
    }
    const files = [[file, ""]];
    const dark = file.replace(".light.", ".dark.");
    if (dark !== file && existsSync(path.join(root, dark))) {
      files[0][1] = "on-light";
      files.push([dark, "on-dark"]);
    }
    const images = files.map(([source, mode]) => {
      const name = `pictures/${path.basename(source)}`;
      const { width, height } = size(path.join(root, source));
      copies.set(source, name);
      return `<img src="${up}${name}" class="${mode}" width="${width}" height="${height}" loading="lazy" alt="${escapeHTML(alt)}">`;
    });
    const kind = path.basename(file).includes("phone") ? "shot phone" : "shot";
    const below = caption ? element("figcaption", escapeHTML(caption)) : "";
    return `<figure class="${kind}">${images.join("")}${below}</figure>`;
  }

  // A drawing takes the place of a mermaid block. It names the block that it was drawn
  // from, so a block that changes later fails here until the drawing does too.
  function drawing(source) {
    const hash = createHash("sha256").update(source.trim()).digest("hex").slice(0, 12);
    const file = path.join(root, "manual/drawings", `${hash}.svg`);
    if (existsSync(file)) return `<figure class="drawing">${readFileSync(file, "utf8")}</figure>`;
    fail(`a mermaid block has no drawing: manual/drawings/${hash}.svg`);
    return "";
  }

  const marked = new Marked({
    renderer: {
      heading({ tokens, depth }) {
        const html = this.parser.parseInline(tokens);
        const text = plain(html);
        const id = original?.headings[page.headings.length]?.id ?? slug(text);
        page.same.sections.push(depth);
        page.headings.push({ depth, text, id });
        if (depth === 1) {
          page.title = text;
          return "";
        }
        return `<h${depth} id="${id}">${html}<a class="anchor" href="#${id}" aria-label="${words.anchor}">#</a></h${depth}>\n`;
      },
      link({ href, tokens }) {
        return `<a href="${escapeHTML(link(href))}">${this.parser.parseInline(tokens)}</a>`;
      },
      image({ href, text, title }) {
        return picture(href, text, title);
      },
      paragraph({ tokens }) {
        const html = this.parser.parseInline(tokens);
        return tokens.length === 1 && tokens[0].type === "image" ? html : `<p>${html}</p>\n`;
      },
      table(token) {
        const row = (cells, tag) =>
          element("tr", cells.map((cell) => element(tag, this.parser.parseInline(cell.tokens))).join(""));
        const body = token.rows.map((cells) => row(cells, "td")).join("");
        return `<div class="table" tabindex="0" role="region" aria-label="${words.table}"><table><thead>${row(token.header, "th")}</thead><tbody>${body}</tbody></table></div>\n`;
      },
      // The words after the language name the block. An answer starts with its status, as
      // in ```json 200 OK, and is set beside the request before it.
      code({ text, lang: info = "" }) {
        const [language, ...words] = info.split(" ");
        if (language === "mermaid") return drawing(text);
        const label = words.join(" ");
        const answer = /^\d{3}\b/.test(label);
        const caption = label ? element("figcaption", escapeHTML(label)) : "";
        page.same.code.push([language, answer && label, text]);
        return `<figure class="code${answer ? " answer" : ""}" data-lang="${escapeHTML(language)}">${caption}<pre tabindex="0"><code>${escapeHTML(text)}</code></pre></figure>\n`;
      },
    },
  });
  const source = readFileSync(path.join(root, page.source), "utf8");
  page.html = marked
    .parse(source)
    .replace(
      /(<figure class="code" (?:(?!<\/figure>)[\s\S])*<\/figure>)\s*(<figure class="code answer"[\s\S]*?<\/figure>)/g,
      '<div class="exchange">$1$2</div>',
    );
  if (!page.title) fail("no # title");
  if (original) compare(page, original, fail);
  page.text = plain(page.html.replace(/<a class="anchor"[^>]*>#<\/a>/g, " "))
    .replace(/\s+/g, " ")
    .trim();
}

// Sentences may be in another order, and so the links.
function compare(page, original, fail) {
  page.same.links.sort();
  original.same.links.sort();
  for (const [kind, list] of Object.entries(original.same)) {
    const own = page.same[kind].map((one) => JSON.stringify(one));
    const wanted = list.map((one) => JSON.stringify(one));
    const at = Array.from({ length: Math.max(own.length, wanted.length) }).findIndex(
      (_, i) => own[i] !== wanted[i],
    );
    if (at >= 0)
      fail(
        `${kind} differ from ${original.source}: ${own[at] ?? "nothing"} instead of ${wanted[at] ?? "nothing"}`,
      );
  }
}

// The size in pixels of a PNG or a JPEG, so that the page does not jump while it loads.
function size(file) {
  const data = readFileSync(file);
  if (data.readUInt32BE(0) === 0x89504e47)
    return { width: data.readUInt32BE(16), height: data.readUInt32BE(20) };
  for (let at = 2; at < data.length; at += 2 + data.readUInt16BE(at + 2)) {
    const marker = data[at + 1];
    if (marker >= 0xc0 && marker <= 0xc3)
      return { width: data.readUInt16BE(at + 7), height: data.readUInt16BE(at + 5) };
  }
  throw new Error(`${file} is not a PNG or a JPEG`);
}

const keys = (words, before = "") =>
  Object.entries(words).flatMap(([key, value]) =>
    typeof value === "object" ? keys(value, `${before}${key}.`) : [before + key],
  );
// Who comes to the front page from elsewhere gets the language that they chose before, or
// that of their browser.
const greet = `if(!document.referrer.startsWith(location.origin+"/")){let l;try{l=localStorage.getItem("museion-language")}catch{}
for(const p of [l,...navigator.languages]){const c=p?.slice(0,2).toLowerCase();if(c==="en")break;if(${JSON.stringify(languages)}.includes(c)){location.replace(c+"/");break}}}`;
const pad = (number) => String(number).padStart(2, "0");
const current = (yes, value = "page") => (yes ? ` aria-current="${value}"` : "");

function layout(page, { lang, words, home, sections, pages }) {
  const { section, up } = page;
  const at = pages.indexOf(page);
  const other = page.lang === lang ? "" : ` lang="${page.lang}"`;
  const choices = sites
    .map((s) => {
      const { url } = s.pageOf.get(page.file);
      return `<a href="${up}${url}" lang="${s.words.code}" hreflang="${s.words.code}" data-language="${s.lang}"${current(s.lang === lang, "true")}>${s.words.name}</a>`;
    })
    .join("");
  const tabs = sections
    .map((s) => `<a href="${up}${s.path}"${current(s === section, "true")}>${s.title}</a>`)
    .join("");
  const chapters = section.groups
    .map(
      (group) =>
        `<h2>${escapeHTML(group.title)}</h2><ol>${group.pages
          .map(
            (p) =>
              `<li><a href="${up}${p.url}"${current(p === page)}><span class="n">${pad(p.number)}</span>${escapeHTML(p.title)}</a></li>`,
          )
          .join("")}</ol>`,
    )
    .join("");
  const parts = page.headings.filter((h) => h.depth === 2);
  const contents =
    parts.length > 1
      ? `<nav class="contents" aria-label="${words.contents}"><h2>${words.contents}</h2><ul${other}>${parts
          .map((h) => `<li><a href="#${h.id}">${escapeHTML(h.text)}</a></li>`)
          .join("")}</ul></nav>`
      : "";
  const step = (p, rel, word) => {
    if (!p) return "<span></span>";
    const label = p.section === section ? word : `${word} · ${p.section.title}`;
    return `<a rel="${rel}" href="${up}${p.url}"><small>${label}</small><span>${escapeHTML(p.title)}</span></a>`;
  };
  const front = page === pages[0];
  const title = front ? words.manual : `${page.title} · Museion ${section.title}`;
  return `<!doctype html>
<html lang="${words.code}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escapeHTML(title)}</title>
<meta name="description" content="${escapeHTML(page.text.slice(0, 155))}">
<link rel="icon" href="${up}favicon.svg">
<script>try{document.documentElement.dataset.theme=localStorage.getItem("theme")||"system"}catch{}</script>${front && lang === "en" ? `\n<script>${greet}</script>` : ""}
<link rel="stylesheet" href="${up}tokens.css">
<link rel="stylesheet" href="${up}base.css">
<script type="module" src="${up}manual.js"></script>
</head>
<body data-home="${up}${home}" data-words="${escapeHTML(JSON.stringify(words.script))}">
<a class="skip" href="#page">${words.skip}</a>
<div class="where" aria-hidden="true"><b>${escapeHTML(page.title)}</b><span></span><i></i></div>
<header class="bar">
<a class="brand" href="${up}${home}">Museion</a>
<nav class="tabs" aria-label="${words.sections}">${tabs}</nav>
<div class="tools">
<button type="button" class="icon" id="find" aria-label="${words.script.search}" aria-keyshortcuts="/"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10.500 4a6.500 6.500 0 1 0 0 13a6.500 6.500 0 0 0 0-13M15.500 15.500L20 20"/></svg></button>
<button type="button" class="icon" popovertarget="languages" aria-label="${words.language}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4a8 8 0 1 0 0 16a8 8 0 0 0 0-16M4 12h16M12 4c-5 5-5 11 0 16M12 4c5 5 5 11 0 16"/></svg></button>
<button type="button" class="icon" id="theme" aria-label="${words.theme}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4a8 8 0 1 0 0 16a8 8 0 0 0 0-16"/><path class="half" d="M12 4a8 8 0 0 1 0 16z"/></svg></button>
</div>
<nav id="languages" popover aria-label="${words.language}">${choices}</nav>
</header>
<div class="desk">
<details class="chapters"><summary>${escapeHTML(section.title)} · ${escapeHTML(page.title)}</summary><nav aria-label="${words.chapters}">${chapters}</nav></details>
<main id="page">
<p class="number">${words.chapter} ${pad(page.number)}</p>
<h1${other}>${escapeHTML(page.title)}</h1>
${other && `<p class="only">${words.only}</p>\n`}<article${other}>
${page.html}</article>
<nav class="steps" aria-label="${words.steps}">${step(pages[at - 1], "prev", words.previous)}${step(pages[at + 1], "next", words.next)}</nav>
<footer><a href="${repository}${page.source}">${words.source}</a></footer>
</main>
${contents}
</div>
</body>
</html>
`;
}

for (const one of sites)
  for (const page of one.pages)
    if (existsSync(path.join(root, page.file))) render(page, one);
    else problems.push(`${page.file} is in chapters.json, but does not exist`);
for (const { pages } of sites)
  for (const page of pages)
    for (const { to, anchor } of page.links ?? [])
      if (anchor && !to.headings?.some((h) => h.id === anchor))
        problems.push(`${page.source}: ${to.file} has no section #${anchor}`);
// A chapter that is translated, but not in English, would be left out without a word.
for (const file of globSync("manual/content/*/*/*.md", { cwd: root }))
  if (!english.pageOf.has(inEnglish(file))) problems.push(`${file} is no page of chapters.json`);
for (const { lang, words } of sites)
  for (const key of keys(english.words))
    if (!keys(words).includes(key)) problems.push(`manual/content/${lang}/words.json has no ${key}`);

if (problems.length) {
  console.error(problems.join("\n"));
  process.exit(1);
}
// Only now, so that a build that fails leaves the last good one.
rmSync(dist, { recursive: true, force: true });
for (const one of sites) {
  for (const page of one.pages) {
    mkdirSync(path.join(dist, page.url), { recursive: true });
    writeFileSync(path.join(dist, page.url, "index.html"), layout(page, one));
  }
  const found = one.pages.map(({ url, title, section, headings, text }) => ({
    url: url.slice(one.home.length),
    title,
    section: section.title,
    headings: headings.filter((h) => h.depth > 1).map(({ id, text: name }) => [id, name]),
    text,
  }));
  writeFileSync(path.join(dist, one.home, "search.json"), JSON.stringify(found));
}
for (const [from, to] of copies) cpSync(path.join(root, from), path.join(dist, to), { recursive: true });
const count = sites.map(({ lang, pages }) => `${pages.filter((page) => page.lang === lang).length} ${lang}`);
console.log(`${count.join(", ")} pages in ${path.relative(root, dist)}`);
