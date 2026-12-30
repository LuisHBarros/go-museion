// Takes every picture of the manual again: `make web build`, then `node manual/shots.mjs`.
// Names as arguments take only those: `node manual/shots.mjs home book`.
// It runs bin/museion on a temporary database and folder, fills it through the API with
// public-domain books (downloaded once into manual/shots/.cache) and photographs it.
import { execFileSync, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { createRequire } from "node:module";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";

// The packages of the web app: the manual has none of its own for this.
const web = createRequire(new URL("../web/package.json", import.meta.url));
const { chromium, request } = web("@playwright/test");
const { strFromU8, strToU8, unzipSync, zipSync } = web("fflate");

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const out = path.join(root, "manual/shots");
const cache = path.join(out, ".cache");
const wanted = process.argv.slice(2);

/* ---------- The books ---------- */

// Project Gutenberg: the texts and cover art are in the public domain in the USA. The files
// keep the Project Gutenberg licence and are not committed. The mirror is the one for programs.
const gutenberg = "https://gutenberg.pglaf.org";
// Wikimedia Commons: Winsor McCay (died 1934), pages printed 1905-1908, public domain.
const commons = "https://commons.wikimedia.org/wiki/Special:FilePath/";

// In the order they are added, so the last one is the newest on the shelf.
// [Gutenberg id or key, title, first published, genres, description]
const books = [
  [
    84,
    "Frankenstein",
    "1818-01-01",
    ["Gothic", "Science fiction"],
    "A young student makes a living creature, runs from it, and learns what it costs to be left alone.",
  ],
  [
    2701,
    "Moby-Dick",
    "1851-10-18",
    ["Adventure"],
    "Ishmael signs on to a whaler whose captain is after one white whale and nothing else.",
  ],
  [
    11,
    "Alice’s Adventures in Wonderland",
    "1865-11-26",
    ["Children’s", "Fantasy"],
    "Alice follows a white rabbit down a hole and finds that nobody there argues fairly.",
  ],
  [
    215,
    "The Call of the Wild",
    "1903-07-01",
    ["Adventure"],
    "A house dog is stolen, sold north, and has to become something older to survive the Yukon.",
  ],
  [
    36,
    "The War of the Worlds",
    "1898-01-01",
    ["Science fiction"],
    "Cylinders from Mars land in the Surrey heath, and the Empire finds out how it feels.",
  ],
  [
    289,
    "The Wind in the Willows",
    "1908-10-08",
    ["Children’s"],
    "Mole leaves his spring cleaning and meets Rat, Badger and a toad with a weakness for motor cars.",
  ],
  [
    55,
    "The Wonderful Wizard of Oz",
    "1900-05-17",
    ["Children’s", "Fantasy"],
    "A cyclone drops Dorothy a long way from Kansas. The road home is paved with yellow brick.",
  ],
  [
    "anne",
    "Anne of Green Gables",
    "1908-06-13",
    ["Children’s"],
    "Matthew and Marilla send for a boy to help on the farm. The orphanage sends Anne.",
  ],
  [
    345,
    "Dracula",
    "1897-05-26",
    ["Gothic"],
    "Letters and diaries follow a count who has bought a house in England.",
  ],
  [
    113,
    "The Secret Garden",
    "1911-08-01",
    ["Children’s"],
    "A sour little girl finds a locked garden on the moor, and both of them come back to life.",
  ],
  [
    244,
    "A Study in Scarlet",
    "1887-11-01",
    ["Mystery"],
    "Dr. Watson needs someone to share the rent, and meets Sherlock Holmes.",
    1,
  ],
  [
    "nemo1",
    "Little Nemo in Slumberland, No. 1",
    "1905-10-15",
    ["Comics"],
    "The first Sunday pages. King Morpheus sends for Nemo, and Nemo keeps waking up.",
  ],
  [
    174,
    "The Picture of Dorian Gray",
    "1890-07-01",
    ["Gothic"],
    "A portrait grows old and ugly so that the man in it does not have to.",
  ],
  [
    1661,
    "The Adventures of Sherlock Holmes",
    "1892-10-14",
    ["Mystery"],
    "Twelve cases from Baker Street, from a scandal in Bohemia to the Copper Beeches.",
    2,
  ],
  [
    "nemo2",
    "Little Nemo in Slumberland, No. 2",
    "1906-01-07",
    ["Comics"],
    "Winter and spring of 1906: the road to the palace is longer than it looked.",
  ],
  [
    16,
    "Peter Pan",
    "1911-10-01",
    ["Children’s", "Fantasy"],
    "The boy who will not grow up comes to the Darlings’ window looking for his shadow.",
  ],
  [
    2852,
    "The Hound of the Baskervilles",
    "1902-04-01",
    ["Mystery", "Gothic"],
    "An old curse, a death on the moor, and the footprints of a gigantic hound. Holmes sends Watson ahead.",
    3,
  ],
  [
    "nemo3",
    "Little Nemo in Slumberland, No. 3",
    "1907-09-01",
    ["Comics"],
    "Late 1907: the pages grow stranger and the beds taller.",
  ],
  [
    1342,
    "Pride and Prejudice",
    "1813-01-28",
    ["Romance"],
    "Five sisters, a mother in a hurry, and a proud man who improves on acquaintance.",
  ],
];
const issues = {
  nemo1: [
    "1905-10-15.jpg",
    "in Slumberland (1905-10-22).jpeg",
    "1905-10-29.jpg",
    "1905-11-05.jpg",
    "1905-11-12.jpg",
  ],
  nemo2: ["1906-01-07.jpg", "1906-02-04.jpg", "1906-03-04.jpg", "1906-04-22.jpg", "1906-05-06.jpg"],
  nemo3: ["1907-09-01.jpg", "1907-09-15.jpg", "1907-09-22.jpg", "1907-10-06.jpg", "1907-11-03.jpg"],
};

async function download(url, name) {
  const file = path.join(cache, name);
  if (existsSync(file)) return readFileSync(file);
  console.log("downloading", name);
  const res = await fetch(url, {
    headers: { "User-Agent": "museion-manual-shots/1.0" },
    signal: AbortSignal.timeout(300000),
  });
  if (!res.ok) throw new Error(`${res.status} ${url}`);
  const data = Buffer.from(await res.arrayBuffer());
  writeFileSync(file + ".part", data);
  renameSync(file + ".part", file);
  await sleep(1000); // go easy on the site
  return data;
}

const epubOf = (id) => download(`${gutenberg}/cache/epub/${id}/pg${id}-images-3.epub`, `pg${id}.epub`);

// The one PDF is printed here from a Gutenberg EPUB: its cover first, then a real text layer.
async function pdfOf(id) {
  const file = path.join(cache, `pg${id}.pdf`);
  if (existsSync(file)) return readFileSync(file);
  const zip = unzipSync(await epubOf(id));
  const names = Object.keys(zip);
  const opfName = names.find((n) => n.endsWith(".opf"));
  const opf = strFromU8(zip[opfName]);
  const folder = path.posix.dirname(opfName);
  const items = Object.fromEntries(
    [...opf.matchAll(/<item [^>]*>/g)].map(([tag]) => [
      / id="([^"]+)"/.exec(tag)[1],
      /href="([^"]+)"/.exec(tag)[1],
    ]),
  );
  const texts = [...opf.matchAll(/idref="([^"]+)"/g)]
    .map(([, ref]) => items[ref])
    .filter((href) => !href.includes("wrap"))
    .map((href) => /<body[^>]*>([\s\S]*)<\/body>/.exec(strFromU8(zip[path.posix.join(folder, href)]))[1]);
  const cover = names.find((n) => n.endsWith("_cover.jpg"));
  const image = `data:image/jpeg;base64,${Buffer.from(zip[cover]).toString("base64")}`;
  const printer = await chromium.launch();
  const page = await printer.newPage();
  await page.setContent(`<style>
    @page { size: 6in 9in; margin: .8in .7in; } @page :first { margin: 0; }
    body { margin: 0; font: 12pt/1.55 Georgia, serif; text-align: justify; }
    img { max-width: 100%; } .face { display: block; width: 6in; height: 9in; break-after: page; }
    h2 { break-before: page; text-align: center; font-weight: normal; margin: 1in 0 .4in; }
    p { margin: 0; text-indent: 1.3em; } .pg-boilerplate, img:not(.face) { display: none; }
    </style><img class="face" src="${image}">${texts.join("")}`);
  const data = await page.pdf({ preferCSSPageSize: true, printBackground: true });
  await printer.close();
  writeFileSync(file, data);
  return data;
}

async function fileOf(key, title, date) {
  if (key === "anne") return { name: `${title}.pdf`, mimeType: "application/pdf", buffer: await pdfOf(45) };
  if (typeof key === "number") {
    return { name: `${title}.epub`, mimeType: "application/epub+zip", buffer: await epubOf(key) };
  }
  const number = key.slice(-1);
  const files = {
    "ComicInfo.xml": strToU8(
      `<ComicInfo><Title>${title}</Title><Series>Little Nemo in Slumberland</Series><Number>${number}</Number>` +
        `<Writer>Winsor McCay</Writer><Year>${date.slice(0, 4)}</Year><LanguageISO>en</LanguageISO></ComicInfo>`,
    ),
  };
  for (const [i, page] of issues[key].entries()) {
    const url = `${commons}${encodeURIComponent("Little Nemo " + page)}?width=1280`;
    files[`${i + 1}.jpg`] = [await download(url, `${key}-${i + 1}.jpg`), { level: 0 }];
  }
  return {
    name: `${title}.cbz`,
    mimeType: "application/vnd.comicbook+zip",
    buffer: Buffer.from(zipSync(files)),
  };
}

/* ---------- The server ---------- */

const freePort = () =>
  new Promise((resolve) => {
    const s = createServer().listen(0, () => {
      const { port } = s.address();
      s.close(() => resolve(port));
    });
  });

const work = mkdtempSync(path.join(tmpdir(), "museion-shots-"));
let server, browser;
function cleanup() {
  server?.kill();
  rmSync(work, { recursive: true, force: true });
}
for (const signal of ["SIGINT", "SIGTERM"])
  process.on(signal, () => {
    cleanup();
    process.exit(1);
  });

const token = randomBytes(16).toString("hex");
const password = randomBytes(9).toString("base64url") + "-a1";
let base;

async function start() {
  const bin = path.join(root, "bin/museion");
  if (!existsSync(bin)) throw new Error("bin/museion is missing: run `make web build`");
  const port = await freePort();
  // Only these: nothing of the caller's own .env or environment reaches the server.
  const env = {
    PATH: process.env.PATH,
    PORT: String(port),
    DB_DRIVER: "sqlite",
    DB_NAME: path.join(work, "museion.db"),
    DATA_DIR: path.join(work, "data"),
    SETUP_TOKEN: token,
    MIN_FREE_DISK_MB: "100",
  };
  execFileSync(bin, ["migrate", "up"], { cwd: work, env, stdio: "ignore" });
  const log = openSync(path.join(work, "server.log"), "w");
  server = spawn(bin, [], { cwd: work, env, stdio: ["ignore", log, log] });
  base = `http://localhost:${port}`;
  for (let i = 0; i < 100; i++) {
    if (
      await fetch(base + "/health").then(
        (r) => r.ok,
        () => false,
      )
    )
      return;
    await sleep(100);
  }
  throw new Error("the server did not start:\n" + readFileSync(path.join(work, "server.log"), "utf8"));
}

const client = () => request.newContext({ baseURL: base, extraHTTPHeaders: { "X-Museion-Client": "web" } });
async function call(api, method, url, data, more = {}) {
  const res = await api.fetch(url, { method, data, ...more });
  if (!res.ok()) throw new Error(`${method} ${url}: ${res.status()} ${await res.text()}`);
  return res.status() === 204 ? undefined : res.json();
}

/* ---------- Taking a picture ---------- */

const desktop = { viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1.5 };
const phone = { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true };
let session; // the owner's cookie

// Fonts, pictures (also those inside a book page) and pages have arrived, and nothing moves.
async function settled(page) {
  await page.waitForLoadState("networkidle");
  await page.waitForFunction(async () => {
    await document.fonts.ready;
    const all = (node) =>
      [...node.querySelectorAll("*")].flatMap((e) => [e, ...(e.shadowRoot ? all(e.shadowRoot) : [])]);
    const seen = (e) => {
      const r = e.getBoundingClientRect();
      return r.width && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
    };
    if (document.querySelector("#screen-read.empty, #read-open:not([hidden])")) return false;
    if (/Loading…|Searching…/.test(document.body.innerText)) return false;
    return all(document)
      .filter(seen)
      .every(
        (e) =>
          !e.matches(".coming") && (!(e instanceof HTMLImageElement) || (e.complete && e.naturalWidth > 0)),
      );
  });
}

async function shoot(name, take, theme) {
  const context = await browser.newContext({
    ...(name.endsWith("-phone") ? phone : desktop),
    baseURL: base,
    colorScheme: theme,
    reducedMotion: "reduce",
    locale: "en-US",
    timezoneId: "UTC",
    storageState: take.signedOut ? undefined : session,
  });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(20000);
    if (take.look) await context.addInitScript(([k, v]) => localStorage.setItem(k, v), take.look);
    await take.before?.(page);
    await page.goto(take.url);
    await settled(page);
    await take.act?.(page);
    await settled(page);
    let last, image;
    for (let i = 0; i < 12; i++) {
      // The reader hides its bars after a while: a moving pointer brings them back.
      if (take.url.includes("/read") && !take.still) await page.mouse.move(640 + (i % 2), 20);
      await page.evaluate(() => document.activeElement?.blur());
      image = await page.screenshot({ type: "jpeg", quality: 76, animations: "disabled" });
      if (last?.equals(image)) break;
      last = image;
      await page.waitForTimeout(250);
    }
    writeFileSync(path.join(out, `${name}.${theme}.jpg`), image);
    console.log(`${name}.${theme}`);
  } catch (error) {
    throw new Error(`${name}.${theme}: ${error.message}`);
  } finally {
    await context.close();
  }
}

// Both themes of every wanted picture, a few pages at a time. None of them changes data.
async function takeAll(list) {
  const queue = Object.entries(list)
    .filter(([name]) => !wanted.length || wanted.includes(name))
    .flatMap(([name, take]) => ["light", "dark"].map((theme) => [name, take, theme]));
  const failed = [];
  await Promise.all(
    Array.from({ length: 4 }, async () => {
      for (let job = queue.shift(); job; job = queue.shift())
        await shoot(...job).catch((e) => failed.push(e));
    }),
  );
  if (failed.length) throw new AggregateError(failed, failed.map((e) => e.message).join("\n"));
}

const button = (page, name) => page.getByRole("button", { name, exact: true });
const textLook = (paper) => ["museion-look-text", JSON.stringify({ view: -1, size: 17, paper, face: 0 })];
const comicLook = (id, view, paper = 3) => [
  `museion-look-${id}`,
  JSON.stringify({ view, rtl: false, paper }),
];

/* ---------- The story ---------- */

async function signedOutShots() {
  await takeAll({
    setup: {
      url: "/",
      signedOut: true,
      act: async (page) => {
        await page.locator(".hero .pill").click();
        await page.locator("#username").fill("reader");
        await page.locator("#email").fill("reader@example.com");
      },
    },
  });
}

async function createOwner(api) {
  const owner = { username: "reader", password, email: "reader@example.com", setup_token: token };
  await call(api, "POST", "/auth/register", owner);
  await call(api, "POST", "/auth/login", { username: "reader", password, cookie: true });
  session = await api.storageState();
}

async function addPeople(api) {
  const people = ["marta", "joaquim", "irene", "tobias"];
  const ids = {};
  for (const name of people) {
    const user = { username: name, email: `${name}@example.com`, password, role: "user" };
    ids[name] = (await call(api, "POST", "/admin/users", user)).id;
  }
  await call(api, "PUT", `/admin/users/${ids.irene}/role`, { role: "sudo" });
  for (const name of people.slice(0, 3)) {
    const other = await client();
    await call(other, "POST", "/auth/login", { username: name, password });
    await other.dispose();
  }
  await call(api, "PUT", `/admin/users/${ids.tobias}/disabled`, { disabled: true });
  const options = await call(api, "GET", "/settings/server");
  await call(api, "PUT", "/settings/server", {
    server_name: "Museion",
    registration_mode: "closed",
    session_ttl_hours: options.session_ttl_hours,
    login_max_attempts: options.login_max_attempts,
    login_lockout_minutes: options.login_lockout_minutes,
    cleanup_interval_hours: 24,
  });
  await call(api, "POST", "/settings/storage/cleanup", { dry_run: true });
}

async function addBooks(api) {
  const id = {};
  const genres = {};
  const series = {};
  for (const [key, title, date, kinds, description, number] of books) {
    const multipart = { file: await fileOf(key, title, date) };
    const res = await call(api, "POST", "/library/books/upload", undefined, { multipart, timeout: 60000 });
    const { book_id, error } = res.results[0];
    if (!book_id) throw new Error(`${title}: ${error}`);
    id[key] = book_id;
    for (const name of kinds) genres[name] ??= (await call(api, "POST", "/library/genres", { name })).id;
    if (number)
      series.holmes ??= (await call(api, "POST", "/library/series", { name: "Sherlock Holmes" })).id;
    const book = await call(api, "GET", `/library/books/${book_id}`);
    await call(api, "PUT", `/library/books/${book_id}`, {
      title,
      description,
      language: "en",
      published_at: date,
      series_id: number ? series.holmes : book.series_id,
      series_index: number ?? book.series_index,
      author_ids: book.author_ids,
      genre_ids: kinds.map((name) => genres[name]),
      publisher_id: book.publisher_id,
      isbn: "",
    });
  }
  // Covers are made later, one by one.
  for (let i = 0; ; i++) {
    const { items } = await call(api, "GET", "/library/books?limit=200");
    const bare = items.filter((b) => !b.cover_url);
    if (!bare.length) break;
    if (i > 100) {
      console.log("no cover:", bare.map((b) => b.title).join(", "));
      break;
    }
    await sleep(200);
  }
  return id;
}

async function readAndKeep(api, id) {
  const chapter = (n) => `cfi:epubcfi(/6/${n}!/4)`;
  const place = async (key, locator, percent) => {
    await sleep(550); // the server takes two saves a second
    const data = { locator, percent, finished: percent === 1 };
    await call(api, "PUT", `/library/books/${id[key]}/progress`, data);
  };
  for (const key of [11, 215, 244, 36]) await place(key, chapter(4), 1);
  // Oldest first: the last one is in the middle of Home.
  await place(345, chapter(14), 0.37);
  await place("anne", "page:12", 0.04);
  await place(289, chapter(10), 0.55);
  await place("nemo2", "page:2", 0.6);
  await place(2852, chapter(16), 0.64);
  await place(84, chapter(12), 0.23);
  await place("nemo1", "page:1", 0.4);
  await place(174, chapter(8), 0.29);
  await place(1342, textAt, 0.42);

  const mark = (key, locator, percent, note, quote = "") =>
    call(api, "POST", `/library/books/${id[key]}/bookmarks`, { locator, percent, note, quote });
  await mark(
    2852,
    chapter(8),
    0.21,
    "The warning made of newspaper words. Who reads the Times this closely?",
  );
  await mark(2852, chapter(16), 0.64, "Watson is on his own from here. Check the light in the window.");

  for (const key of [1342, 2852, "nemo1", 289, 55, 345])
    await call(api, "PUT", `/library/books/${id[key]}/favorite`);

  const collections = [
    ["Rainy evenings", "Fog, moors and lamps. Best read with the window shut.", [2852, 345, 84, 174, 244]],
    ["Read aloud", "One chapter a night, voices optional.", [289, 11, 55, 16, 113]],
    ["Sunday pages", "Newspaper dreams, one full page at a time.", ["nemo1", "nemo2", "nemo3"]],
  ];
  const made = [];
  for (const [name, description, held] of collections) {
    const c = await call(api, "POST", "/collections", { name, description });
    for (const key of held) await call(api, "PUT", `/collections/${c.id}/books/${id[key]}`);
    made.push(c.id);
  }
  return made;
}

// The note in Pride and Prejudice is made in the reader, which knows where the passage is.
const textAt = "cfi:epubcfi(/6/4!/4/150/1:0)"; // the start of chapter II
async function underline(id) {
  const context = await browser.newContext({
    ...desktop,
    baseURL: base,
    storageState: session,
    reducedMotion: "reduce",
  });
  await context.addInitScript(([k, v]) => localStorage.setItem(k, v), textLook(3));
  const page = await context.newPage();
  await page.goto(`/app/books/${id}/read?at=${textAt}`);
  await settled(page);
  const lines = page.locator("#read-stage .side .flow p");
  // The reader hides the paragraphs of the chapter that are on other pages.
  await lines.filter({ visible: true }).first().waitFor();
  const found = await lines.evaluateAll((paragraphs) => {
    for (const p of paragraphs) {
      const text = document.createTreeWalker(p, NodeFilter.SHOW_TEXT).nextNode();
      if (!text || text.length < 60) continue;
      const stop = text.data.slice(40).search(/[.;!?]/);
      const range = new Range();
      range.setStart(text, 0);
      range.setEnd(text, stop < 0 ? 60 : 41 + stop);
      const r = range.getClientRects()[0];
      // Only what shows through the window of its page, away from the edges.
      const win = p.closest(".window").getBoundingClientRect();
      if (
        !r ||
        r.left < win.left ||
        r.right > win.right ||
        r.top < win.top + 100 ||
        r.bottom > win.bottom - 100
      )
        continue;
      getSelection().setBaseAndExtent(text, 0, text, range.endOffset);
      return true;
    }
    return false;
  });
  if (!found) throw new Error("no passage to underline at " + textAt);
  await page.locator("#read-pick").click();
  await page
    .locator("#read-note textarea")
    .fill("Read this one aloud. The whole book is in the way she says it.");
  const saved = page.waitForResponse(
    (r) => r.url().endsWith("/bookmarks") && r.request().method() === "POST",
  );
  await page.locator('#read-note button[type="submit"]').click();
  if (!(await saved).ok()) throw new Error("the note was not saved");
  await context.close();
}

function libraryShots(id, collections) {
  const book = (key) => `/app/books/${id[key]}`;
  const read = (key, at) => `${book(key)}/read?at=${at}`;
  const novel = { url: read(1342, textAt), look: textLook(3) };
  return {
    home: { url: "/app/" },
    "home-phone": { url: "/app/" },
    library: { url: "/app/library" },
    "library-filter": {
      url: "/app/library",
      act: async (page) => {
        await page.getByRole("button", { name: /^genre ·/ }).click();
        await page.locator("#picker-list button").nth(3).waitFor();
      },
    },
    search: {
      url: "/app/",
      act: async (page) => {
        await button(page, "Search the library").click();
        await page.locator("#find-q").fill("doyle");
        await page.locator("#found li").nth(2).waitFor();
      },
    },
    book: { url: book(2852) },
    "book-phone": { url: book(1342) },
    "book-more": { url: book(2852), act: (page) => button(page, "••• More").click() },
    edit: { url: book(2852) + "/edit" },
    "keep-dialog": {
      url: book(2852),
      act: async (page) => {
        await button(page, "Add to a collection").click();
        await page.locator("#keep-list li").nth(2).waitFor();
      },
    },
    collections: { url: "/app/collections" },
    collection: { url: `/app/collections/${collections[0]}` },
    favorites: { url: "/app/favorites" },
    account: { url: "/app/account" },
    menu: { url: "/app/", act: (page) => page.locator(".who").click() },
    upload: {
      url: "/app/admin",
      // The answers are made up, so that the books look new and nothing changes.
      before: async (page) => {
        const answers = [id[1342], id.nemo3, id[2852]];
        await page.route("**/library/books/upload", (route) =>
          route.fulfill({ status: 201, json: { results: [{ book_id: answers.shift() }] } }),
        );
      },
      act: async (page) => {
        const files = ["pride-and-prejudice.epub", "little-nemo-3.cbz", "hound-of-the-baskervilles.epub"];
        await page
          .getByLabel("Files to add")
          .setInputFiles(
            files.map((name) => ({ name, buffer: Buffer.from(name), mimeType: "application/octet-stream" })),
          );
        await page.locator(".arrivals .cover").nth(2).waitFor();
        await page
          .locator(".arrivals li")
          .first()
          .evaluate((e) => scrollBy(0, e.getBoundingClientRect().bottom - innerHeight + 40));
      },
    },
    people: { url: "/app/admin/people" },
    "person-new": {
      url: "/app/admin/people",
      act: async (page) => {
        await button(page, "Add a person").click();
        const dialog = page.getByRole("dialog");
        await dialog.getByLabel("Username").fill("helena");
        await dialog.getByLabel("Email").fill("helena@example.com");
        await dialog.getByLabel("New password").fill("a-first-password-1");
      },
    },
    "server-settings": { url: "/app/admin/settings" },
    storage: {
      url: "/app/admin/settings",
      act: (page) =>
        page
          .getByRole("heading", { name: "Storage" })
          .evaluate((e) => scrollTo(0, e.getBoundingClientRect().top + scrollY - 40)),
    },
    history: { url: "/app/admin/history" },
    "reader-epub": novel,
    "reader-epub-dark": { url: novel.url, look: textLook(2) },
    "reader-epub-settings": {
      ...novel,
      act: async (page) => {
        await page.locator("#read-how button").nth(3).hover();
        await page.locator("#reading-options").waitFor();
      },
      still: true,
    },
    "reader-epub-contents": {
      ...novel,
      act: async (page) => {
        await page.locator("#read-toc").click();
        await page.locator("#toc-list .chapter").first().waitFor();
      },
    },
    "reader-epub-note": {
      ...novel,
      act: async (page) => {
        await page.locator("#read-stage .noted").first().click();
        await page.locator("#read-note textarea").waitFor();
      },
    },
    "reader-epub-phone": { url: read(1342, textAt), look: textLook(3) },
    "reader-epub-options-phone": {
      url: read(1342, textAt),
      look: textLook(3),
      act: async (page) => {
        await page.locator("#read-options").click();
        // The ruler has rolled in.
        await page.locator("#read-drawer .ruler:not(.turning)").waitFor();
      },
      still: true,
    },
    "reader-comic": { url: read("nemo1", 2), look: comicLook(id.nemo1, 1) },
    "reader-comic-two": { url: read("nemo1", 2), look: comicLook(id.nemo1, 0) },
    "reader-comic-strip": { url: read("nemo1", 2), look: comicLook(id.nemo1, 2) },
    "reader-comic-phone": { url: read("nemo1", 3), look: comicLook(id.nemo1, 1) },
    "reader-pdf": { url: read("anne", 6), look: comicLook(id.anne, 0) },
    "reader-pdf-dark": { url: read("anne", 6), look: comicLook(id.anne, 0, 2) },
  };
}

try {
  mkdirSync(cache, { recursive: true });
  // Download before the server starts.
  for (const [key, title, date] of books) await fileOf(key, title, date);
  const began = Date.now();
  await start();
  browser = await chromium.launch();
  await signedOutShots();
  const api = await client();
  await createOwner(api);
  await takeAll({ "home-empty": { url: "/app/" } });
  await addPeople(api);
  const id = await addBooks(api);
  const collections = await readAndKeep(api, id);
  await underline(id[1342]);
  await takeAll(libraryShots(id, collections));
  console.log(`done in ${Math.round((Date.now() - began) / 1000)} s`);
} finally {
  await browser?.close();
  if (server?.exitCode === null) {
    server.kill();
    await once(server, "exit");
  }
  cleanup();
}
