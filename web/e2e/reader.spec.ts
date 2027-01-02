import { chromium, expect, type Page, type Route, test } from "@playwright/test";
import { strToU8, unzipSync, type Zippable, zipSync } from "fflate";
import { owner, signIn } from "./session";

const chapters = [1, 2, 3, 4, 5];

async function comic(page: Page) {
  const files: Zippable = { "edition.txt": strToU8(crypto.randomUUID()) };
  for (const n of chapters) {
    const url = await page.evaluate((number) => {
      const canvas = document.createElement("canvas");
      canvas.width = 240;
      canvas.height = 360;
      const ctx = canvas.getContext("2d");
      if (!ctx) throw new Error("No canvas");
      ctx.fillStyle = "#fbeaca";
      ctx.fillRect(0, 0, 240, 360);
      ctx.fillStyle = "black";
      ctx.font = "32px serif";
      ctx.fillText(`Page ${number}`, 30, 110);
      return canvas.toDataURL("image/png");
    }, n);
    files[`${n}.png`] = Buffer.from(url.split(",")[1], "base64");
  }
  return Buffer.from(zipSync(files));
}

function epub() {
  const files: Zippable = {
    mimetype: [strToU8("application/epub+zip"), { level: 0 }],
    "META-INF/container.xml": strToU8(
      `<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
    ),
    "diagram.png": Buffer.from(
      "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=",
      "base64",
    ),
    "book.opf": strToU8(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
 <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>The crossing</dc:title><dc:language>en</dc:language><dc:identifier id="uid">urn:uuid:${crypto.randomUUID()}</dc:identifier><meta property="dcterms:modified">2026-01-01T00:00:00Z</meta></metadata>
 <manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>${chapters.map((n) => `<item id="c${n}" href="${n}.xhtml" media-type="application/xhtml+xml"/>`).join("")}</manifest>
 <spine>${chapters.map((n) => `<itemref idref="c${n}"/>`).join("")}</spine></package>`),
    "nav.xhtml": strToU8(
      `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head><body><nav epub:type="toc"><ol>${chapters.map((n) => `<li><a href="${n}.xhtml">Crossing ${n}</a><ol><li><a href="${n}.xhtml#start">Section ${n}</a></li></ol></li>`).join("")}</ol></nav></body></html>`,
    ),
  };
  for (const n of chapters)
    files[`${n}.xhtml`] =
      strToU8(`<html xmlns="http://www.w3.org/1999/xhtml"><head><style>section[data-type="chapter"] h2 {color:#8e0012;font-family:sans-serif;font-size:1.3em} p{margin-top:10px}</style><title>Crossing ${n}</title></head><body>
 <section data-type="chapter"><h2>Crossing</h2><img src="diagram.png" alt="Diagram"/></section>
 <p id="start">Lantern ${n} lit the narrow bridge.</p>
 <a href="2.xhtml#start">Next chapter</a>
 <a href="https://example.org/book">Website</a>
 <a href="javascript:alert(1)">Blocked</a>
 <script>document.documentElement.dataset.probe="script"</script>
 <img src="https://outside.invalid/probe.png" alt="test" onerror="document.documentElement.dataset.probe='image'" />
 </body></html>`);
  return Buffer.from(zipSync(files));
}

// ASCII keeps byte offsets identical to string positions in the PDF cross-reference table.
function pdf() {
  return makePdf(false);
}

// Padding keeps the outline out of the ranges that opening the PDF reads.
function makePdf(outlined: boolean, padding = 0) {
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    `<< /Type /Pages /Count ${chapters.length} /Kids [${chapters.map((n) => `${2 * n + 2} 0 R`).join(" ")}] >>`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  for (const n of chapters) {
    const content = `BT /F1 18 Tf 35 345 Td (Lantern ${n} lit the narrow bridge.) Tj ET\nq 100 0 0 100 35 50 cm BI /W 2 /H 1 /CS /RGB /BPC 8 /F /AHx ID ff000000ff00> EI Q\n`;
    objects.push(
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 350 500] /Annots [<< /Type /Annot /Subtype /Link /Rect [35 250 130 280] /Dest [6 0 R /Fit] >> << /Type /Annot /Subtype /Link /Rect [35 180 130 210] /A << /S /URI /URI (https://example.org/book) >> >>] /Resources << /Font << /F1 3 0 R >> >> /Contents ${2 * n + 3} 0 R >>`,
      `<< /Length ${content.length} >>\nstream\n${content}endstream`,
    );
  }
  const filler = `<< /Length ${padding} >>\nstream\n${" ".repeat(padding)}\nendstream`;
  if (padding) objects.push(filler);
  if (outlined) {
    const root = objects.length + 1;
    objects[0] = `<< /Type /Catalog /Pages 2 0 R /Outlines ${root} 0 R /Dests << /middle [8 0 R /Fit] >> >>`;
    objects.push(
      `<< /Type /Outlines /First ${root + 1} 0 R /Last ${root + 8} 0 R >>`,
      `<< /Title (Opening) /Dest [4 0 R /Fit] /First ${root + 2} 0 R /Next ${root + 3} 0 R >>`,
      "<< /Title (Introduction) /Dest [4 0 R /Fit] >>",
      `<< /Title (Missing) /Dest /missing /First ${root + 4} 0 R /Next ${root + 5} 0 R >>`,
      "<< /Title (Ending) /Dest [12 0 R /Fit] >>",
      `<< /Title (Middle) /Dest /middle /Next ${root + 6} 0 R >>`,
      `<< /Title (External) /A << /S /URI /URI (https://example.org/) >> /Next ${root + 7} 0 R >>`,
      `<< /Title (Notes) /Dest [10 0 R /Fit] /Next ${root + 8} 0 R >>`,
      "<< /Title (Sources) /Dest [10 0 R /Fit] >>",
    );
  }
  if (padding) objects.push(filler);
  let file = `%PDF-1.4\n%${crypto.randomUUID()}\n`;
  let xref = `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const [index, object] of objects.entries()) {
    xref += `${String(file.length).padStart(10, "0")} 00000 n \n`;
    file += `${index + 1} 0 obj\n${object}\nendobj\n`;
  }
  return Buffer.from(
    file +
      xref +
      `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${file.length}\n%%EOF\n`,
  );
}

test.use({ viewport: { width: 680, height: 900 }, reducedMotion: "reduce" });
for (const [extension, mimeType, generate] of [
  ["cbz", "application/vnd.comicbook+zip", comic],
  ["epub", "application/epub+zip", epub],
  ["pdf", "application/pdf", pdf],
] as const) {
  test(`${extension} restores reading position and annotations`, async ({ page }) => {
    await signIn(page);
    const external: string[] = [];
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.on("console", (m) => {
      if (m.type() === "error" && !/\b(401|404)\b/.test(m.text())) errors.push(m.text());
    });
    page.on("request", (r) => {
      if (r.url().includes("outside.invalid")) external.push(r.url());
    });
    const upload = await page.request.post("/library/books/upload", {
      headers: { "X-Museion-Client": "web" },
      multipart: { file: { name: `Crossing.${extension}`, mimeType, buffer: await generate(page) } },
    });
    await expect(upload).toBeOK();
    const { book_id: id } = (await upload.json()).results[0];
    expect(id).toBeGreaterThan(0);
    const path = `/library/books/${id}`;
    await page.goto(`/app/books/${id}/read`);
    const where = page.locator("#read-where");
    await expect(where).toHaveText("Page 1 of 5");
    const saved = (endpoint: string, method: string) =>
      page.waitForResponse(
        (r) =>
          new URL(r.url()).pathname === `${path}/${endpoint}` &&
          r.request().method() === method &&
          r.status() !== 401,
      );
    const progress = saved("progress", "PUT");
    if (extension === "cbz") await page.locator("#read-right").click();
    else {
      const stage = page.locator("#read-stage");
      await expect(stage.locator('a[href="https://example.org/book"]')).toHaveAttribute(
        "rel",
        "noopener noreferrer",
      );
      await expect(stage.locator('a[href^="javascript:"]')).toHaveCount(0);
      await stage.locator('a[href="#"]').click();
    }
    await expect(where).toHaveText("Page 2 of 5");
    expect((await progress).ok()).toBe(true);
    const mark = saved("bookmarks", "POST");
    if (extension === "cbz") {
      await expect(page.locator('#read-stage img[alt="Page 2"]')).toBeVisible();
      await page.request.post("/auth/logout", {
        headers: { "X-Museion-Client": "web" },
        failOnStatusCode: true,
      });
      await page.locator("#read-mark").click();
      await expect(page.locator("#auth #username")).toHaveValue(owner.username);
      await page.locator("#auth #password").fill(owner.password);
      await page.locator("#auth button[type=submit]").click();
      await expect(page.locator("#auth")).toBeHidden();
      await expect(where).toHaveText("Page 2 of 5");
    } else {
      const passage = page
        .locator(extension === "epub" ? "#read-stage .flow p" : "#read-stage .line")
        .filter({ hasText: "Lantern 2" })
        .first();
      await expect(passage).toBeVisible();
      await passage.evaluate((element) => {
        const node = document.createTreeWalker(element, NodeFilter.SHOW_TEXT).nextNode();
        if (!node) throw new Error("Missing text");
        const selection = window.getSelection();
        selection?.setBaseAndExtent(node, 0, node, 7);
      });
      await page.locator("#read-pick").click();
      await page.locator("#read-note textarea").fill("A light in the dark");
      await page.locator('#read-note button[type="submit"]').click();
    }
    expect((await mark).ok()).toBe(true);
    await page.reload();
    await expect(where).toHaveText("Page 2 of 5");
    if (extension === "cbz") {
      await expect(page.locator("#read-mark")).toHaveAttribute("aria-pressed", "true");
    } else {
      const underline = page.locator("#read-stage .noted").first();
      await expect(underline).toHaveText("Lantern");
      if (extension === "epub") {
        const size = page.locator("#read-how button").nth(1);
        const original = await size.innerText();
        await size.hover();
        await page.getByRole("menuitemradio", { name: "23px" }).click();
        await expect(size).not.toHaveText(original);
        await expect(underline).toHaveText("Lantern");
        await expect(
          page.locator("#read-stage script, #read-stage [onerror], #read-stage img[src*=outside]"),
        ).toHaveCount(0);
        await expect(page.locator("html")).not.toHaveAttribute("data-probe", /.+/);
        expect(external).toEqual([]);
      }
      await underline.click();
      await expect(page.locator("#read-note textarea")).toHaveValue("A light in the dark");
    }
    for (const width of [320, 768, 1440]) {
      await page.setViewportSize({ width, height: 820 });
      for (const colorScheme of ["light", "dark"] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
        await page.reload();
        await expect(where).toHaveText(width === 1440 ? "Pages 2 and 3 of 5" : "Page 2 of 5");
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      }
    }
    expect(errors).toEqual([]);
  });
}

// The chapters are measured after the first page is shown, and then it is drawn again.
test("a link still works if the page is laid out again while it is pressed", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Pressed.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  await expect(upload).toBeOK();
  const { book_id: id } = (await upload.json()).results[0];
  await page.clock.install(); // the test moves the reader's timers instead of sleeping
  await page.goto(`/app/books/${id}/read`);
  const where = page.locator("#read-where");
  await expect(where).toHaveText("Page 1 of 5");
  await page.locator('#read-stage a[href="#"]').hover();
  await page.mouse.down();
  await page.evaluate(() => window.dispatchEvent(new Event("resize")));
  await page.clock.runFor(400); // longer than the reader waits before it draws again
  await page.mouse.up();
  await expect(where).toHaveText("Page 2 of 5");
});

test("animated page turns continue during a stalled progress save", async ({ page }) => {
  await signIn(page);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Slow.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  await expect(upload).toBeOK();
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  const where = page.locator("#read-where");
  await expect(where).toHaveText("Page 1 of 5");
  const pending = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  await page.route(
    `**/library/books/${id}/progress`,
    async (route) => {
      pending.resolve();
      await release.promise;
      await route.continue();
    },
    { times: 1 },
  );
  try {
    await page.keyboard.press("ArrowRight");
    await pending.promise;
    await page.keyboard.press("ArrowRight");
    await expect(where).toHaveText("Page 3 of 5");
    await expect(page.locator("#read-stage .side .flow p")).toHaveText("Lantern 3 lit the narrow bridge.");
  } finally {
    release.resolve();
  }
  const latest = page.waitForResponse((response) => {
    const request = response.request();
    return (
      response.url().endsWith(`/library/books/${id}/progress`) &&
      request.method() === "PUT" &&
      request.postDataJSON().percent === 0.6
    );
  });
  await page.locator("#read-back").click();
  expect((await latest).status()).toBe(204);
  await page.goto(`/app/books/${id}/read`);
  await expect(where).toHaveText("Page 3 of 5");
});

test("publisher styles, image zoom and wheel navigation", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Styled.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  const heading = page.locator("#read-stage h2");
  await expect(heading).toHaveCSS("color", "rgb(142, 0, 18)");
  await expect(heading).toHaveCSS("font-family", "sans-serif");
  await page.locator("#read-how button").nth(2).click();
  await page.getByRole("menuitemradio", { name: "Literata" }).click();
  await expect(heading).toHaveCSS("font-family", /Literata/);
  const paper = page.locator("#read-how button").nth(3);
  await paper.hover();
  await expect(page.getByRole("menuitemradio", { name: "publisher" })).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toBeHidden();
  await paper.press("ArrowDown");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Enter");
  await expect(heading).toHaveCSS("color", "rgb(186, 99, 110)");
  await expect(page.locator("#read-stage .flow p")).toHaveCSS("color", "rgb(214, 216, 214)");
  for (const theme of ["cream", "white"]) {
    await paper.hover();
    await page.getByRole("menuitemradio", { name: theme }).click();
    await expect(heading).toHaveCSS("color", "rgb(142, 0, 18)");
  }
  await page.locator('#read-stage img[alt="Diagram"]').click();
  const viewer = page.locator(".image-viewer");
  await expect(viewer).toBeVisible();
  await viewer.getByRole("button", { name: "Zoom in" }).click();
  await expect(viewer.locator("img")).toHaveCSS("transform", /matrix\(1.5/);
  await page.mouse.move(340, 420);
  await page.mouse.wheel(0, 120);
  await page.keyboard.press("Escape");
  await expect(viewer).toBeHidden();
  const where = page.locator("#read-where");
  await expect(where).toHaveText("Page 1 of 5");
  await page.mouse.wheel(0, 120);
  await expect(where).toHaveText("Page 2 of 5");
  await expect(async () => {
    await page.mouse.wheel(0, -120);
    await expect(where).toHaveText("Page 1 of 5", { timeout: 200 });
  }).toPass({ timeout: 3000 });
  await expect(where).toHaveText("Page 1 of 5");
  await page.keyboard.press("c");
  await expect(page.locator("#toc-list .chapter")).toHaveCount(5);
  await expect(page.locator("#toc-list [aria-current]")).toContainText("Section 1");
  await page.locator("#toc-list .section").nth(3).click();
  await expect(where).toHaveText("Page 4 of 5");
  await page.setViewportSize({ width: 1440, height: 820 });
  await expect(where).toHaveText("Pages 4 and 5 of 5");
  await page.keyboard.press("c");
  await expect(page.locator("#toc-list [aria-current]")).toContainText("Section 5");
});

test("black paper darkens the whole reader, also in a light theme", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Night.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
  const root = page.locator("#screen-read");
  const choose = async (name: string) => {
    await page.getByRole("button", { name: /^Paper:/ }).click();
    await page.getByRole("menuitemradio", { name, exact: true }).click();
  };
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    await choose("black");
    await expect(root).toHaveCSS("background-color", "rgb(0, 0, 0)");
    await expect(page.locator("#read-back")).toHaveCSS("color", "rgb(255, 255, 255)");
    await expect(page.locator("#read-where")).toHaveCSS("color", "rgb(163, 167, 165)");
    await page.locator("#read-toc").click();
    await expect(page.locator("#toc")).toHaveCSS("color", "rgb(255, 255, 255)");
    await page.keyboard.press("Escape");
    await choose("cream");
    await expect(root).toHaveCSS("background-color", "rgb(239, 230, 210)");
  }
});

test("PDF book map preserves nested destinations and skips broken headings", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Outline.pdf", mimeType: "application/pdf", buffer: makePdf(true) } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  await page.locator("#read-toc").click();
  const map = page.locator("#toc-list");
  await expect(map.locator(".chapter span")).toHaveText(["Opening", "Ending", "Middle", "Notes", "Sources"]);
  await expect(map.locator("progress")).toHaveCount(3);
  await expect(map.locator(".section[aria-current]")).toContainText("Introduction");
  await expect(map.locator("progress").first()).toHaveAttribute("max", "2");
  await map.getByText("Middle").click();
  await expect(page.locator('#read-stage img[alt="Page 3"]')).toBeVisible();
  await page.keyboard.press("c");
  await expect(map.locator("[aria-current]")).toContainText("Middle");
  await map.getByText("Ending").click();
  await page.keyboard.press("c");
  await expect(map.locator("[aria-current]")).toContainText("Ending");
});

test("a PDF has a choice of paper, and remembers it", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Paper.pdf", mimeType: "application/pdf", buffer: pdf() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  const root = page.locator("#screen-read");
  const picture = page.locator('#read-stage img[alt="Page 1"]');
  const paper = page.getByRole("button", { name: /^Paper:/ });
  const choose = async (name: string) => {
    await paper.click();
    await page.getByRole("menuitemradio", { name, exact: true }).click();
  };
  await expect(paper).toHaveText("publisher");
  await expect(root).not.toHaveAttribute("data-paper", /.*/);
  await expect(picture).toHaveCSS("filter", "none");
  await expect(page.locator("#read-toc")).toBeHidden();
  await page.keyboard.press("c");
  await expect(page.locator("#toc")).toBeHidden();
  await paper.click();
  await expect(page.getByRole("menuitemradio")).toHaveText(["cream", "black", "publisher"]);
  await page.keyboard.press("Escape");

  await choose("cream");
  await expect(picture).toHaveCSS("mix-blend-mode", "multiply");
  await expect(page.locator("#read-stage .pg").first()).toHaveCSS("background-color", "rgb(250, 244, 230)");
  await choose("black");
  await expect(picture).toHaveCSS("filter", /invert/);
  await expect(picture).toHaveCSS("mix-blend-mode", "normal");
  // The picture inside the page keeps its colors, also in the sharper drawing for a zoom.
  const kept = page.locator("#read-stage .pg > .kept");
  // pdf.js rounds the places a little.
  const inside = /, (9\.9|10)\S* (69\.9|70)\S* 38\.5\S* (69\.9|70)\S* 38\.5\S* (89\.[89]|90)\S* /;
  await expect(kept).toHaveCSS("filter", "none");
  await expect(kept).toHaveCSS("clip-path", inside);
  await page.keyboard.press("+");
  const zoomed = page.locator("#read-stage .detail .kept");
  await expect(zoomed).toBeVisible();
  await expect(zoomed).toHaveCSS("filter", "none");
  await expect(zoomed).toHaveCSS("clip-path", /^polygon/);
  // Under a perspective, browsers stretch the page instead of drawing it sharp.
  await expect(page.locator("#read-stage")).toHaveCSS("transform", /^matrix\(/);
  await page.keyboard.press("0");

  await page.reload();
  await expect(paper).toHaveText("black");
  await expect(picture).toHaveCSS("filter", /invert/);
  await page.getByRole("button", { name: /^Layout:/ }).click();
  await page.getByRole("menuitemradio", { name: "One long strip" }).click();
  await expect(page.locator("#read-how")).toHaveText("One long strip, on black paper.");
  await expect(page.locator('#read-strip img[alt="Page 1"]')).toHaveCSS("filter", /invert/);

  await choose("publisher");
  await expect(page.locator("#read-strip .kept").first()).toBeHidden();
  await expect(root).not.toHaveAttribute("data-paper", /.*/);
  await expect(page.locator('#read-strip img[alt="Page 1"]')).toHaveCSS("filter", "none");
});

test("a picture in a PDF opens large", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Picture.pdf", mimeType: "application/pdf", buffer: pdf() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  const picture = page.locator("#read-stage").getByRole("button", { name: "Book image" });
  const viewer = page.locator(".image-viewer");
  const drawn = viewer.locator("img");
  await picture.click();
  await expect(viewer).toBeVisible();
  // It is the picture alone: square, red on the left and green on the right.
  await expect
    .poll(() =>
      drawn.evaluate((e: HTMLImageElement) => {
        const canvas = document.createElement("canvas");
        canvas.width = canvas.height = 100;
        const ctx = canvas.getContext("2d");
        if (!ctx || !e.naturalWidth) return [];
        ctx.drawImage(e, 0, 0, 100, 100);
        const at = (x: number) => Array.from(ctx.getImageData(x, 50, 1, 1).data.slice(0, 2));
        return [Math.round((10 * e.naturalWidth) / e.naturalHeight), at(10), at(90)];
      }),
    )
    .toEqual([10, [255, 0], [0, 255]]);
  await viewer.getByRole("button", { name: "Zoom in" }).click();
  await expect(drawn).toHaveCSS("transform", /matrix\(1.5/);
  // The line follows the buttons, and moves the size on its own.
  const line = viewer.getByRole("slider", { name: "Zoom" });
  await expect(line).toHaveAttribute("aria-valuetext", "150%");
  const close = viewer.getByRole("button", { name: "Close image" });
  await line.press("End");
  await expect(drawn).toHaveCSS("transform", /matrix\(8,/);
  // However large the picture is, the controls stay on top of it.
  await close.click({ trial: true });
  await viewer.getByRole("button", { name: "Zoom out" }).click({ trial: true });
  const rail = await line.boundingBox();
  if (!rail) throw new Error("No line");
  await page.mouse.click(rail.x + rail.width / 2, rail.y + rail.height / 2);
  await expect(line).toHaveAttribute("aria-valuetext", /^2[789]\d%$/);
  // Its start is the whole picture, clear of the controls.
  await line.press("Home");
  await expect(drawn).toHaveCSS("transform", /matrix\(1,/);
  const [whole, tools] = [await drawn.boundingBox(), await line.boundingBox()];
  if (!whole || !tools) throw new Error("No picture");
  expect(whole.y).toBeGreaterThanOrEqual(0);
  expect(whole.y + whole.height).toBeLessThanOrEqual(tools.y);
  await page.keyboard.press("Escape");
  await expect(viewer).toBeHidden();

  await picture.focus();
  await page.keyboard.press("Enter");
  await expect(viewer).toBeVisible();
  await viewer.getByRole("button", { name: "Close image" }).click();
  await expect(viewer).toBeHidden();

  // A drag that starts on it moves the zoomed page.
  for (let i = 0; i < 2; i++) await page.keyboard.press("+");
  const before = await picture.boundingBox();
  if (!before) throw new Error("No picture");
  // Near its top: the rest is under the controls.
  const [x, y] = [before.x + before.width / 2, before.y + 20];
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + 40, y - 60, { steps: 5 });
  await page.mouse.up();
  await expect.poll(async () => (await picture.boundingBox())?.y).toBeLessThan(before.y - 30);
  await expect(viewer).toBeHidden();
});

test("a zoomed PDF is as sharp as a dense screen", async ({ browser }) => {
  const context = await browser.newContext({
    deviceScaleFactor: 2,
    viewport: { width: 1200, height: 800 },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Sharp.pdf", mimeType: "application/pdf", buffer: pdf() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  // The words come only after the page has its final size.
  await expect(page.locator("#read-stage .line").first()).toBeAttached();
  const detail = page.locator("#read-stage .detail canvas:not(.kept)");
  await expect(detail).toHaveCount(0);
  for (let i = 0; i < 5; i++) await page.keyboard.press("+");
  const density = () => detail.evaluate((e: HTMLCanvasElement) => e.width / e.getBoundingClientRect().width);
  await expect.poll(density).toBeCloseTo(2, 1);
  // It covers what is in the window, also after a move.
  const covers = () =>
    detail.evaluate((e) => {
      const r = e.getBoundingClientRect();
      return r.top <= 0 && r.left <= 0 && r.right >= innerWidth && r.bottom >= innerHeight;
    });
  await expect.poll(covers).toBe(true);
  await page.mouse.move(600, 400);
  await page.mouse.wheel(0, 900);
  await expect.poll(covers).toBe(true);
  await expect.poll(density).toBeCloseTo(2, 1);
  // Between two zooms the last sharp drawing stays until the next one is there.
  await page.evaluate(() => {
    const stage = document.querySelector("#read-stage");
    if (!stage) throw new Error("No stage");
    new MutationObserver(() => {
      if (!stage.querySelector(".detail")) document.documentElement.dataset.soft = "yes";
    }).observe(stage, { childList: true, subtree: true });
  });
  await page.keyboard.press("-");
  await expect.poll(covers).toBe(true);
  await page.keyboard.press("+");
  await expect.poll(density).toBeCloseTo(2, 1);
  await expect(page.locator("html")).not.toHaveAttribute("data-soft", "yes");
  await page.keyboard.press("0");
  await expect(detail).toHaveCount(0);
  await context.close();
});

test("Portuguese controls leave EPUB content intact", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "English.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto("/app/");
  await page.locator(".who").click();
  await page.getByRole("button", { name: "Language: English" }).click();
  await page.getByRole("menuitemradio", { name: "Português" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "pt-BR");
  await page.setViewportSize({ width: 375, height: 800 });
  await page.goto(`/app/books/${id}/read`);
  await expect(page.locator("#read-where")).toHaveText("Página 1 de 5");
  await expect(page.locator("#read-stage .flow p")).toHaveText("Lantern 1 lit the narrow bridge.");
  await page.getByRole("button", { name: "Sumário" }).click();
  await expect(page.locator("#toc-title")).toHaveText("Mapa do livro");
  await expect(page.locator("#toc-list [aria-current]")).toContainText("Section 1");
});

const snippet = `const (
    Ldate = 1 << iota      //  1 : Shift 1 to the left 0.  0000 0001
    Ltime                  //  2 : Shift 1 to the left 1.  0000 0010
    LUTC                   // 32 : Shift 1 to the left 5.  0010 0000
)

fmt.Println(Ldate, Ltime, LUTC)`;
const json = '{\n    "ready": true,\n    "retries": 2\n}';
const highlightedJson = json.replace(/"\w+"/g, (key) => `<b>${key}</b>`);
const query = "SELECT name\nFROM packages\nWHERE ready = true;";
const transcript = "$ psql packages\npackages=> SELECT count(*) FROM packages;\n    2";
const command = "go run ./cmd/demo";

// A browser prints a real PDF: subset fonts, separate runs and no literal indentation.
// Only Chromium can print, so it makes the file for the other browsers too.
async function printed() {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  await page.setContent(
    `<style>body{font:14px serif}pre,code{font-family:monospace;font-size:11px}.centered{text-align:center}</style>
     <p>Shifting with <code>iota</code> sets one bit for each constant, as the <code>log</code> package does.</p>
     <pre>${snippet.replaceAll("<", "&lt;")}</pre>
     <p>The following options are read at startup.</p><pre>${highlightedJson}</pre>
     <p>Read the package names from the database.</p><pre class="centered">${query}</pre>
     <p>Open a database session to count packages.</p><pre>${transcript}</pre>
     <p>Start the demo server from the project directory.</p><pre>${command}</pre>
     <p>Each flag is a power of two. ${crypto.randomUUID()}</p>`,
  );
  const file = await page.pdf();
  await browser.close();
  return file;
}
function codeEpub() {
  const files = unzipSync(epub());
  const code = snippet.replaceAll("<", "&lt;").replaceAll("    ", "\u00a0\u00a0\u00a0 ");
  files["1.xhtml"] = strToU8(
    `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Bits</title>
     <style>.typewriter{font-family:monospace;white-space:pre-wrap}</style></head><body>
     <p>Lantern flags use <code>iota</code>.</p><div class="sourceCode"><pre><code>${code}</code></pre></div>
     <div class="typewriter">${highlightedJson}</div>
     <div data-type="programlisting"><code>${query.replaceAll("\n", "<br/>")}</code></div>
     <div class="terminal"><samp>${transcript.replaceAll("    ", "\u00a0".repeat(4)).replaceAll("\n", "<br/>")}</samp></div>
     <p><code>${command}</code></p><p>Use <code>go run</code> to start the demo.</p></body></html>`,
  );
  return Buffer.from(zipSync(files));
}
for (const [extension, mimeType] of [
  ["epub", "application/epub+zip"],
  ["pdf", "application/pdf"],
] as const) {
  test(`${extension} code is copied with its lines and indentation`, async ({ page }) => {
    await signIn(page);
    if (extension === "epub") await page.setViewportSize({ width: 680, height: 1100 });
    // Clipboard permissions differ by browser, so only the last step is replaced.
    await page.addInitScript(() => {
      navigator.clipboard.writeText = async (text) => {
        document.documentElement.dataset.copied = text;
      };
    });
    const buffer = extension === "pdf" ? await printed() : codeEpub();
    const upload = await page.request.post("/library/books/upload", {
      headers: { "X-Museion-Client": "web" },
      multipart: { file: { name: `Bits.${extension}`, mimeType, buffer } },
    });
    await expect(upload).toBeOK();
    const { book_id: id } = (await upload.json()).results[0];
    await page.goto(`/app/books/${id}/read`);
    const copy = page.locator("#read-stage").getByRole("button", { name: "Copy code" });
    const expected = [snippet, json, query, transcript, command];
    await expect(copy).toHaveCount(expected.length);
    const where = await page.locator("#read-where").innerText();
    for (const [index, text] of expected.entries()) {
      const button = copy.nth(index);
      await expect(async () => {
        await button.click({ timeout: 1000 });
        await expect(page.locator("html")).toHaveAttribute("data-copied", text, { timeout: 1000 });
        const frame = await page.locator("#read-stage .pg").boundingBox({ timeout: 1000 });
        const box = await button.boundingBox({ timeout: 1000 });
        if (!frame || !box) throw new Error("The page was drawn again");
        expect(box.x + box.width).toBeLessThanOrEqual(frame.x + frame.width + 1);
        expect(box.y).toBeGreaterThanOrEqual(frame.y);
      }).toPass({ timeout: 10000 });
    }
    await expect(page.locator("#read-status")).toHaveText("Code copied.");
    await expect(page.locator("#read-where")).toHaveText(where);
  });
}

test("the font size is chosen by the pixel and kept, also from the four older sizes", async ({ page }) => {
  await signIn(page);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Sizes.epub", mimeType: "application/epub+zip", buffer: epub() } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto("/app/");
  await page.evaluate(() => localStorage.setItem("museion-look-text", '{"size":2}'));
  await page.goto(`/app/books/${id}/read`);
  const button = page.getByRole("button", { name: "Font size" });
  const letters = page.locator("#read-stage .flow").first();
  await expect(button).toHaveText("23px");
  await button.click();
  await expect(page.getByRole("menuitemradio", { name: "23px" })).toBeInViewport();
  await page.getByRole("menuitemradio", { name: "13px" }).click();
  await expect(letters).toHaveCSS("font-size", "13px");
  await page.keyboard.press("-");
  await expect(letters).toHaveCSS("font-size", "12px");
  await page.reload();
  await expect(button).toHaveText("12px");
  await expect(letters).toHaveCSS("font-size", "12px");
});

// Every word is different, so a word that is lost, moved or shown twice is found.
function longEpub(picture: Buffer<ArrayBuffer>) {
  const files = unzipSync(epub());
  let next = 0;
  const words = (many: number) => Array.from({ length: many }, () => `w${next++}`).join(" ");
  const p = (many = 60) => `<p>${words(many)}</p>`;
  const part =
    () => `<section class="part"><h2>${words(3)}</h2>${p()}<div><div class="box">${p()}${p(90)}</div></div>
    <blockquote>${p(40)}</blockquote><ul><li>${words(12)}</li><li>${words(30)}</li></ul>
    <p>\u00a0</p>${p()}<table><tr><td>${words(9)}</td></tr><tr><td>${words(9)}</td></tr></table>
    <figure><img src="tall.png" alt=""/></figure>${p(150)}${p(20)}</section>`;
  const lines = Array.from({ length: 70 }, (_, i) => `line ${i}`);
  const document = (body: string) =>
    strToU8(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Long</title><style>
      .part{padding-top:24px;margin-top:30px} .box{padding-top:12px;border-top:2px solid #888888} .part + .part h2{margin-top:40px}
      </style></head><body>${body}</body></html>`);
  files["tall.png"] = picture;
  files["1.xhtml"] = document(Array.from({ length: 8 }, part).join(""));
  files["2.xhtml"] = document(
    `${p()}<div class="programlisting">${lines.map((line) => `<div>${line}</div>`).join("")}</div>${p()}`,
  );
  files["3.xhtml"] = strToU8("<html><body><p>Not closed</body></html>");
  files["4.xhtml"] = document(Array.from({ length: 3 }, part).join(""));
  return { buffer: Buffer.from(zipSync(files)), count: next, lines };
}

test("a long EPUB shows every word once, and finds its places again", async ({ page }) => {
  test.setTimeout(120000);
  await signIn(page);
  await page.addInitScript(() => {
    navigator.clipboard.writeText = async (text) => {
      document.documentElement.dataset.copied = text;
    };
  });
  const picture = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 200;
    canvas.height = 300;
    canvas.getContext("2d")?.fillRect(0, 0, 200, 300);
    return canvas.toDataURL("image/png");
  });
  const book = longEpub(Buffer.from(picture.split(",")[1], "base64"));
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Long.epub", mimeType: "application/epub+zip", buffer: book.buffer } },
  });
  await expect(upload).toBeOK();
  const { book_id: id } = (await upload.json()).results[0];
  await page.goto(`/app/books/${id}/read`);
  const where = page.locator("#read-where");
  // About 30 while only the first chapter is measured, and over 40 once all of them are.
  await expect(where).toHaveText(/^Page 1 of (3[5-9]|[4-9]\d)$/);
  const total = Number((await where.innerText()).split(" ").at(-1));
  const seen: string[] = [];
  let hidden = 0;
  let broken = 0;
  let copied = false;
  for (let n = 1; n <= total; n++) {
    await expect(where).toHaveText(`Page ${n} of ${total}`);
    const sheet = page.locator("#read-stage .side .window");
    await expect
      .poll(() =>
        sheet.locator("img").evaluateAll((all) => all.every((img) => (img as HTMLImageElement).complete)),
      )
      .toBe(true);
    const shown = await sheet.evaluate((view) => {
      const frame = view.getBoundingClientRect();
      const found: string[] = [];
      const walker = document.createTreeWalker(view, NodeFilter.SHOW_TEXT);
      const range = new Range();
      for (let node = walker.nextNode() as Text | null; node; node = walker.nextNode() as Text | null)
        for (const word of node.data.matchAll(/w\d+/g)) {
          range.setStart(node, word.index);
          range.setEnd(node, word.index + word[0].length);
          const box = range.getClientRects()[0];
          if (!box) continue;
          const x = box.x + box.width / 2 - frame.x;
          const y = box.y + box.height / 2 - frame.y;
          if (x > 0 && x < frame.width && y > 0 && y < frame.height) found.push(word[0]);
        }
      return { found, hidden: view.querySelectorAll('[style*="display: none"]').length };
    });
    seen.push(...shown.found);
    if (shown.hidden) hidden++;
    if (await page.getByText("Invalid EPUB document.").count()) broken++;
    const copy = page.locator("#read-stage").getByRole("button", { name: "Copy code" });
    if (await copy.count()) {
      await copy.first().click();
      await expect(page.locator("html")).toHaveAttribute("data-copied", book.lines.join("\n"));
      copied = true;
    }
    if (n < total) await page.keyboard.press("ArrowRight");
  }
  expect(seen).toEqual(Array.from({ length: book.count }, (_, i) => `w${i}`));
  expect(hidden).toBeGreaterThan(total / 2);
  expect(broken).toBe(1);
  expect(copied).toBe(true);
  const middle = Math.floor(total / 3);
  const saved = page.waitForResponse(
    (r) => r.url().endsWith(`/library/books/${id}/progress`) && r.request().method() === "PUT",
  );
  await page.locator("#read-slide").fill(String(middle - 1));
  await expect(where).toHaveText(`Page ${middle} of ${total}`);
  await saved;
  await page.reload();
  await expect(where).toHaveText(`Page ${middle} of ${total}`);
});

test.describe("the options drawer of a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });
  for (const [extension, mimeType, generate, groups] of [
    ["epub", "application/epub+zip", epub, ["Layout", "Size", "Font", "Paper"]],
    ["pdf", "application/pdf", pdf, ["Layout", "Direction", "Paper"]],
    ["cbz", "application/vnd.comicbook+zip", comic, ["Layout", "Direction"]],
  ] as const)
    test(`${extension} shows each option that it has, and applies it at once`, async ({ page }) => {
      await signIn(page);
      const upload = await page.request.post("/library/books/upload", {
        headers: { "X-Museion-Client": "web" },
        multipart: { file: { name: `Drawer.${extension}`, mimeType, buffer: await generate(page) } },
      });
      const { book_id: id } = (await upload.json()).results[0];
      await page.goto(`/app/books/${id}/read`);
      const reader = page.locator("#screen-read");
      const line = page.getByRole("button", { name: /^Reading options/ });
      const drawer = page.locator("#read-drawer");
      const where = page.locator("#read-where");
      await expect(where).toHaveText("Page 1 of 5");
      await expect(page.locator("#read-how")).toBeHidden();
      await expect(line).toContainText("One page");
      await expect(drawer).toBeHidden();

      await line.click();
      await expect(line).toHaveAttribute("aria-expanded", "true");
      const shown = drawer.getByRole("radiogroup");
      await expect(shown).toHaveCount(groups.length);
      await expect(shown.first().locator("label")).toHaveText(["One page", "Two pages", "Long strip"]);
      for (const [i, name] of groups.entries()) await expect(shown.nth(i)).toHaveAccessibleName(name);
      if (extension !== "cbz") {
        await drawer.getByRole("radio", { name: "black" }).check();
        await expect(reader).toHaveAttribute("data-paper", "black");
        await expect(line).toContainText("on black paper.");
      }
      await drawer.getByRole("radio", { name: "Long strip" }).check();
      await expect(page.locator("#read-strip")).toBeVisible();
      await expect(drawer.getByRole("radio", { name: "Long strip" })).toBeFocused();
      // A strip has no direction.
      await expect(drawer.getByRole("radiogroup", { name: "Direction" })).toHaveCount(0);
      await drawer.getByRole("radio", { name: "One page" }).check();

      // Escape closes the drawer and not the book, and the focus is not lost.
      await page.keyboard.press("Escape");
      await expect(drawer).toBeHidden();
      await expect(line).toBeFocused();
      await expect(page).toHaveURL(new RegExp(`/books/${id}/read$`));

      // A tap on the side of the page closes the drawer, and does not turn the page.
      await line.click();
      await expect(drawer).toBeVisible();
      await page.touchscreen.tap(370, 200);
      await expect(drawer).toBeHidden();
      await expect(where).toHaveText("Page 1 of 5");

      await page.setViewportSize({ width: 900, height: 844 });
      await expect(line).toBeHidden();
      await expect(page.locator("#read-how")).toBeVisible();
    });

  test("the names of the options fit on a small phone in each language", async ({ page }) => {
    await signIn(page);
    const upload = await page.request.post("/library/books/upload", {
      headers: { "X-Museion-Client": "web" },
      multipart: { file: { name: "Small.epub", mimeType: "application/epub+zip", buffer: epub() } },
    });
    const { book_id: id } = (await upload.json()).results[0];
    await page.setViewportSize({ width: 320, height: 568 });
    for (const language of ["en", "pt", "es"]) {
      await page.goto("/app/");
      await page.evaluate((code) => localStorage.setItem("museion-language", code), language);
      await page.goto(`/app/books/${id}/read`);
      await page.locator("#read-options").click();
      await page.evaluate(() => document.fonts.ready.then(() => true));
      const collisions = await page.locator("#read-drawer > div").evaluateAll((rows) =>
        rows.flatMap((row) => {
          const names = Array.from(row.querySelectorAll(":scope > span, :scope > label > span"));
          const right = row.getBoundingClientRect().right + 1;
          return names
            .filter((name, i) => {
              const next = names[i + 1]?.getBoundingClientRect().left ?? right;
              return name.getBoundingClientRect().left + name.scrollWidth > next;
            })
            .map((name) => name.textContent);
        }),
      );
      expect(collisions, language).toEqual([]);
    }
  });

  for (const reducedMotion of ["reduce", "no-preference"] as const)
    test(`the ruler sets the size of the letters, motion: ${reducedMotion}`, async ({ page }) => {
      await page.emulateMedia({ reducedMotion });
      await signIn(page);
      const upload = await page.request.post("/library/books/upload", {
        headers: { "X-Museion-Client": "web" },
        multipart: { file: { name: "Ruler.epub", mimeType: "application/epub+zip", buffer: epub() } },
      });
      const { book_id: id } = (await upload.json()).results[0];
      await page.goto(`/app/books/${id}/read`);
      const line = page.locator("#read-options");
      const letters = page.locator("#read-stage .flow").first();
      const size = (n: number) => page.getByRole("radio", { name: String(n), exact: true });
      const track = page.locator("#read-drawer .track");
      const slide = (n: number) =>
        track.evaluate((e, left) => e.scrollTo({ left, behavior: "instant" }), (n - 10) * 41);
      const chosen = async (n: number) => {
        await expect(letters).toHaveCSS("font-size", `${n}px`);
        await expect(size(n)).toBeChecked();
        await expect.poll(() => track.evaluate((e) => Math.round(e.scrollLeft / 41) + 10)).toBe(n);
      };
      await expect(line).toContainText("17px");
      await line.click();
      await expect(page.locator("#read-drawer .turning")).toHaveCount(0);
      // Opening turns the drum in, and changes nothing.
      await chosen(17);
      await size(19).click();
      await chosen(19);
      await expect(size(19)).toBeFocused();
      await page.keyboard.press("ArrowLeft");
      await chosen(18);
      await slide(32);
      await chosen(32);
      await slide(10);
      await chosen(10);
      // Closed while the drum still turns: the number in the middle counts.
      await slide(13);
      await page.keyboard.press("Escape");
      await expect(letters).toHaveCSS("font-size", "13px");
      // So does a number that was pressed, though the drum did not reach it.
      await line.click();
      await size(15).click();
      await page.keyboard.press("Escape");
      await expect(letters).toHaveCSS("font-size", "15px");
      // A wider screen has no ruler, and keeps the size.
      await line.click();
      await page.setViewportSize({ width: 900, height: 844 });
      await expect(line).toHaveAttribute("aria-expanded", "false");
      await expect(page.locator("#read-how")).toContainText("15px");
      await page.setViewportSize({ width: 390, height: 844 });
      await expect(line).toBeVisible();
      await page.locator("#read-back").focus();
      await page.keyboard.press("-");
      await expect(letters).toHaveCSS("font-size", "14px");
      await line.click();
      await chosen(14);
      await page.reload();
      await expect(line).toContainText("14px");
    });

  test("a pull opens and closes the drawer, and the bars wait for it", async ({ page }) => {
    await signIn(page);
    const upload = await page.request.post("/library/books/upload", {
      headers: { "X-Museion-Client": "web" },
      multipart: { file: { name: "Pull.epub", mimeType: "application/epub+zip", buffer: epub() } },
    });
    const { book_id: id } = (await upload.json()).results[0];
    await page.clock.install();
    await page.goto(`/app/books/${id}/read`);
    await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
    const drawer = page.locator("#read-drawer");
    // As a browser sends a pull that starts and ends on the same button: with a click.
    const pull = (selector: string, distance: number) =>
      page.locator(selector).evaluate((target, dy) => {
        const { y } = target.getBoundingClientRect();
        const finger = { bubbles: true, pointerType: "touch" };
        target.dispatchEvent(new PointerEvent("pointerdown", { ...finger, clientY: y }));
        target.dispatchEvent(new PointerEvent("pointerup", { ...finger, clientY: y + dy }));
        target.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
      }, distance);
    await pull("#read-options", -80);
    await expect(drawer).toBeVisible();
    await page.clock.runFor(10000);
    await expect(page.locator("#screen-read")).not.toHaveClass(/quiet/);
    await pull("#read-slide", 80);
    await expect(drawer).toBeVisible();
    await pull("#read-options", 80);
    await expect(drawer).toBeHidden();
    await page.locator("#read-back").evaluate((e) => (e as HTMLElement).focus());
    await page.locator("#read-back").evaluate((e) => (e as HTMLElement).blur());
    await page.clock.runFor(10000);
    await expect(page.locator("#screen-read")).toHaveClass(/quiet/);
  });
});

test.describe("opening a book", () => {
  // Writes down each time the screen comes or goes, how full its line is, and each page number.
  async function watch(page: Page) {
    await page.addInitScript(() => {
      const seen = {
        screen: [] as string[],
        say: [] as string[],
        where: [] as string[],
        done: [] as number[],
      };
      Object.assign(window, { seen });
      const add = <T>(list: T[], value: T) => {
        if (list.at(-1) !== value) list.push(value);
      };
      new MutationObserver(() => {
        const screen = document.querySelector<HTMLElement>("#read-open");
        if (!screen) return;
        add(seen.screen, screen.hidden ? "hidden" : "shown");
        if (!screen.hidden) add(seen.done, Number(screen.style.getPropertyValue("--done")));
        const said = screen.querySelector("output")?.textContent;
        if (said) add(seen.say, said);
        const where = document.querySelector("#read-where")?.textContent;
        if (where) add(seen.where, where);
      }).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    });
  }
  type Seen = { screen: string[]; say: string[]; where: string[]; done: number[] };
  const seen = (page: Page) => page.evaluate(() => (window as unknown as { seen: Seen }).seen);
  async function add(page: Page, name: string, mimeType: string, buffer: Buffer) {
    const upload = await page.request.post("/library/books/upload", {
      headers: { "X-Museion-Client": "web" },
      multipart: { file: { name, mimeType, buffer } },
    });
    await expect(upload).toBeOK();
    return (await upload.json()).results[0].book_id as number;
  }
  function gate() {
    const { promise, resolve } = Promise.withResolvers<void>();
    return { promise, open: resolve };
  }
  const formats = [
    ["cbz", "application/vnd.comicbook+zip", comic, "**/pages/0"],
    ["epub", "application/epub+zip", epub, "**/file"],
    ["pdf", "application/pdf", pdf, "**/file"],
  ] as const;

  for (const motion of ["reduce", "no-preference"] as const)
    for (const [extension, mimeType, generate, slow] of formats)
      test(`${extension} shows one screen until the page is there, motion: ${motion}`, async ({ page }) => {
        await page.emulateMedia({ reducedMotion: motion });
        await signIn(page);
        const id = await add(page, `Opening.${extension}`, mimeType, await generate(page));
        await watch(page);
        const wait = gate();
        await page.route(slow, async (route) => {
          await wait.promise;
          await route.continue();
        });
        const saved: string[] = [];
        page.on("request", (r) => r.method() === "PUT" && saved.push(r.url()));
        await page.goto(`/app/books/${id}/read`);
        const screen = page.locator("#read-open");
        await expect(screen).toBeVisible();
        await expect(screen.locator(".opening-title")).not.toBeEmpty();
        await expect(screen.locator("output")).toHaveText("Loading the book…");
        await expect(page.locator("#read-back")).toHaveText("Back to the book");
        await expect(page.locator("#read-mark")).toBeHidden();
        const loops = await screen.evaluate(
          (e) =>
            e.getAnimations({ subtree: true }).filter((a) => a.effect?.getTiming().iterations === Infinity)
              .length,
        );
        if (motion === "reduce") expect(loops).toBe(0);
        else expect(loops).toBeGreaterThan(0);
        await page.keyboard.press("ArrowRight");
        await page.mouse.wheel(0, 300);
        await page.mouse.click(660, 400);
        wait.open();
        await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
        await expect(screen).toBeHidden();
        await page.keyboard.press("ArrowRight");
        await expect(page.locator("#read-where")).toHaveText("Page 2 of 5");
        const { screen: changes, done } = await seen(page);
        expect(changes).toEqual(["hidden", "shown", "hidden"]);
        expect(done).toEqual([...done].sort((a, b) => a - b));
        await expect.poll(() => saved.length).toBe(1);
      });

  test("a long EPUB opens at its place, with a page number that stays", async ({ page }) => {
    await signIn(page);
    const picture = await page.evaluate(() => document.createElement("canvas").toDataURL("image/png"));
    const book = longEpub(Buffer.from(picture.split(",")[1], "base64"));
    const id = await add(page, "Place.epub", "application/epub+zip", book.buffer);
    await watch(page);
    await page.route("**/file", async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 700));
      await route.continue();
    });
    const where = page.locator("#read-where");
    await page.goto(`/app/books/${id}/read`);
    await expect(where).toHaveText(/^Page 1 of /);
    expect((await seen(page)).say).toEqual(["Loading the book…", "Counting the pages…"]);
    const total = Number((await where.innerText()).split(" ").at(-1));
    const near = `Page ${total - 2} of ${total}`;
    const stored = page.waitForResponse((r) => r.request().method() === "PUT");
    await page.locator("#read-slide").fill(String(total - 3));
    await stored;
    for (const address of [`/app/books/${id}/read`, `/app/books/${id}/read?at=${total - 2}`]) {
      await page.goto(address);
      await expect(where).toHaveText(near);
      await expect(page.locator("#read-open")).toBeHidden();
      // Longer than the reader waits before it draws again.
      await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 600)));
      const { say, where: numbers, done, screen } = await seen(page);
      expect(numbers).toEqual([near]);
      expect(say).toEqual(["Loading the book…", "Finding your page…"]);
      expect(screen).toEqual(["hidden", "shown", "hidden"]);
      expect(done).toEqual([...done].sort((a, b) => a - b));
    }
  });

  test("a quick book never shows the screen", async ({ page }) => {
    await signIn(page);
    const id = await add(page, "Quick.cbz", "application/vnd.comicbook+zip", await comic(page));
    await watch(page);
    await page.clock.install();
    await page.clock.pauseAt(Date.now() + 1000);
    const drawn = page.waitForResponse("**/pages/0");
    await page.goto(`/app/books/${id}/read`);
    await drawn;
    await expect(page.locator("#read-stage .pg:not(.coming)")).toHaveCount(1);
    await page.clock.runFor(400);
    await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
    await page.clock.runFor(2000);
    expect((await seen(page)).screen).toEqual(["hidden"]);
  });

  test("the way back leaves at once and stops the download", async ({ page }) => {
    await signIn(page);
    const id = await add(page, "Back.epub", "application/epub+zip", epub());
    for (const leave of [() => page.locator("#read-back").click(), () => page.keyboard.press("Escape")]) {
      await page.route("**/file", () => {}, { times: 1 });
      const stopped = page.waitForEvent("requestfailed", (r) => r.url().endsWith("/file"));
      await page.goto(`/app/books/${id}/read`);
      await expect(page.locator("#read-open")).toBeVisible();
      await leave();
      await expect(page).toHaveURL(new RegExp(`/app/books/${id}$`));
      await stopped;
    }
  });

  test("what cannot be opened says so in place of the screen", async ({ page }) => {
    await signIn(page);
    const late = async (route: Route) => {
      await new Promise((resolve) => setTimeout(resolve, 800));
      await route.fulfill({ status: 500, json: { error: "internal error" } });
    };
    const text = await add(page, "Broken.epub", "application/epub+zip", epub());
    await page.route("**/file", late);
    await page.goto(`/app/books/${text}/read`);
    await expect(page.locator("#read-open")).toBeVisible();
    await expect(page.locator("#read-none")).toBeVisible();
    await expect(page.locator("#read-open")).toBeHidden();
    const pictures = await add(page, "Broken.cbz", "application/vnd.comicbook+zip", await comic(page));
    await page.route("**/pages/0", late);
    await page.goto(`/app/books/${pictures}/read`);
    await expect(page.locator("#read-open")).toBeVisible();
    await expect(page.locator("#read-stage").getByRole("button", { name: "Try again" })).toBeVisible();
    await expect(page.locator("#read-open")).toBeHidden();
  });

  test("the book opens after signing in again", async ({ page }) => {
    await signIn(page);
    const id = await add(page, "Expired.epub", "application/epub+zip", epub());
    await page.route("**/file", (route) => route.fulfill({ status: 401, json: { error: "unauthorized" } }), {
      times: 1,
    });
    await page.goto(`/app/books/${id}/read`);
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await expect(page.locator("#read-open")).toBeVisible();
    await dialog.locator('input[type="password"]').fill(owner.password);
    await dialog.locator('button[type="submit"]').click();
    await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
    await expect(page.locator("#read-open")).toBeHidden();
  });

  test("the next book of a series has its own title on the screen", async ({ page }) => {
    await signIn(page);
    const headers = { "X-Museion-Client": "web" };
    const name = `Series ${crypto.randomUUID()}`;
    const series = await page.request.post("/library/series", { headers, data: { name } });
    await expect(series).toBeOK();
    const { id: series_id } = await series.json();
    const ids: number[] = [];
    for (const series_index of [1, 2]) {
      const id = await add(page, `N${series_index}.cbz`, "application/vnd.comicbook+zip", await comic(page));
      const data = { title: `Number ${series_index}`, series_id, series_index };
      await expect(await page.request.put(`/library/books/${id}`, { headers, data })).toBeOK();
      ids.push(id);
    }
    await page.goto(`/app/books/${ids[0]}/read`);
    await expect(page.locator("#read-where")).toHaveText("Page 1 of 5");
    await page.keyboard.press("End");
    await page.keyboard.press("ArrowRight");
    const wait = gate();
    await page.route(`**/books/${ids[1]}/pages/0`, async (route) => {
      await wait.promise;
      await route.continue();
    });
    await page.getByRole("button", { name: "Read the next one" }).click();
    await expect(page.locator("#read-open .opening-title")).toHaveText("Number 2");
    await expect(page.locator("#read-open")).toBeVisible();
    wait.open();
    await expect(page.locator("#read-title")).toHaveText("Number 2");
    await expect(page.locator("#read-open")).toBeHidden();
  });

  test("it fits a small phone in each language, light and dark", async ({ page }) => {
    await signIn(page);
    const id = await add(page, "Fits.epub", "application/epub+zip", epub());
    await page.setViewportSize({ width: 320, height: 480 });
    await page.route("**/file", () => {});
    const said = { en: "Loading the book…", pt: "Carregando o livro…", es: "Cargando el libro…" };
    for (const [language, text] of Object.entries(said))
      for (const colorScheme of ["light", "dark"] as const) {
        await page.emulateMedia({ colorScheme });
        await page.goto("/app/");
        await page.evaluate((code) => localStorage.setItem("museion-language", code), language);
        await page.goto(`/app/books/${id}/read`);
        const screen = page.locator("#read-open");
        await expect(screen.locator("output")).toHaveText(text);
        const fits = await screen.evaluate((e) => {
          const top = document.querySelector(".rd-top")?.getBoundingClientRect().bottom ?? 0;
          return Array.from(e.children)
            .map((child) => child.getBoundingClientRect())
            .filter((r) => r.width)
            .every((r) => r.top >= top && r.bottom <= innerHeight && r.left >= 0 && r.right <= innerWidth);
        });
        expect(fits, `${language} ${colorScheme}`).toBe(true);
      }
  });
});

test("PDF book map loads after signing in again", async ({ page }) => {
  await signIn(page);
  const buffer = makePdf(true, 300_000);
  const upload = await page.request.post("/library/books/upload", {
    headers: { "X-Museion-Client": "web" },
    multipart: { file: { name: "Expired.pdf", mimeType: "application/pdf", buffer } },
  });
  const { book_id: id } = (await upload.json()).results[0];
  const outline = buffer.indexOf("/Title (Opening)");
  let expired = false;
  await page.route("**/file", (route) => {
    const range = /bytes=(\d+)-(\d+)/.exec(route.request().headers().range ?? "");
    if (expired || !range || outline < Number(range[1]) || outline > Number(range[2]))
      return route.continue();
    expired = true;
    return route.fulfill({ status: 401, json: { error: "unauthorized" } });
  });
  await page.goto(`/app/books/${id}/read`);
  const dialog = page.getByRole("dialog");
  await dialog.locator('input[type="password"]').fill(owner.password);
  await dialog.locator('button[type="submit"]').click();
  await page.locator("#read-toc").click();
  await expect(page.locator("#toc-list .chapter span")).toHaveText([
    "Opening",
    "Ending",
    "Middle",
    "Notes",
    "Sources",
  ]);
});
