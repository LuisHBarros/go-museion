import { expect, type Page, test } from "@playwright/test";
import { strToU8, type Zippable, zipSync } from "fflate";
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
    "book.opf": strToU8(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
 <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>The crossing</dc:title><dc:language>en</dc:language><dc:identifier id="uid">urn:uuid:${crypto.randomUUID()}</dc:identifier><meta property="dcterms:modified">2026-01-01T00:00:00Z</meta></metadata>
 <manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>${chapters.map((n) => `<item id="c${n}" href="${n}.xhtml" media-type="application/xhtml+xml"/>`).join("")}</manifest>
 <spine>${chapters.map((n) => `<itemref idref="c${n}"/>`).join("")}</spine></package>`),
    "nav.xhtml": strToU8(
      `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head><body><nav epub:type="toc"><ol>${chapters.map((n) => `<li><a href="${n}.xhtml">Crossing ${n}</a></li>`).join("")}</ol></nav></body></html>`,
    ),
  };
  for (const n of chapters)
    files[`${n}.xhtml`] =
      strToU8(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Crossing ${n}</title></head><body>
 <p>Lantern ${n} lit the narrow bridge.</p>
 <script>document.documentElement.dataset.probe="script"</script>
 <img src="https://outside.invalid/probe.png" alt="test" onerror="document.documentElement.dataset.probe='image'" />
 </body></html>`);
  return Buffer.from(zipSync(files));
}

// ASCII keeps byte offsets identical to string positions in the PDF cross-reference table.
function pdf() {
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    `<< /Type /Pages /Count ${chapters.length} /Kids [${chapters.map((n) => `${2 * n + 2} 0 R`).join(" ")}] >>`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  for (const n of chapters) {
    const content = `BT /F1 18 Tf 35 345 Td (Lantern ${n} lit the narrow bridge.) Tj ET\n`;
    objects.push(
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 350 500] /Resources << /Font << /F1 3 0 R >> >> /Contents ${2 * n + 3} 0 R >>`,
      `<< /Length ${content.length} >>\nstream\n${content}endstream`,
    );
  }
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
    await page.locator("#read-right").click();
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
        await size.click();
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
