import { expect, test } from "@playwright/test";
import { strToU8, zipSync } from "fflate";
import { checkScreens } from "./screens";
import { signIn } from "./session";

test("upload, edit, search, favorite and organize a book", async ({ page, baseURL }) => {
  test.setTimeout(120000);
  await signIn(page);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/app/admin");
  const id = crypto.randomUUID();
  const title = "Lanterns " + id;
  const collection = "Travel " + id;
  const image = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 240;
    canvas.height = 360;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("Canvas unavailable");
    ctx.fillStyle = "#efeeeb";
    ctx.fillRect(0, 0, 240, 360);
    ctx.fillStyle = "black";
    ctx.font = "24px serif";
    ctx.fillText("Lanterns", 24, 48);
    return canvas.toDataURL().split(",")[1];
  });
  await page.getByLabel("Files to add").setInputFiles({
    name: "Lanterns.cbz",
    mimeType: "application/vnd.comicbook+zip",
    buffer: Buffer.from(zipSync({ "1.png": Buffer.from(image, "base64"), "edition.txt": strToU8(id) })),
  });
  await page.getByRole("link", { name: "Edit the details" }).click();
  await page.getByLabel("Title", { exact: true }).fill(title);
  const number = page.getByLabel("Number", { exact: true });
  await expect(number).toHaveCSS("appearance", "textfield");
  await number.fill("3");
  const calendar = page.getByRole("button", { name: "Choose publication date" });
  await calendar.click();
  await page.getByLabel("Year", { exact: true }).fill("2024");
  await page.getByLabel("Month", { exact: true }).selectOption({ label: "February" });
  await page.getByRole("button", { name: "2024-02-29" }).click();
  const published = page.getByLabel("First published");
  await expect(published).toHaveValue("2024-02-29");
  await calendar.click();
  await page.getByRole("button", { name: "Next month" }).click();
  await page.keyboard.press("Escape");
  await expect(published).toHaveValue("2024-02-29");
  const genre = "Technical " + id;
  const genres = page.getByLabel("Genres", { exact: true });
  await genres.fill(genre);
  await expect(page.getByRole("button", { name: `Create “${genre}”` })).toBeVisible();
  await genres.press("Enter");
  const selected = page.getByRole("button", { name: `${genre} ×` });
  await expect(selected).toBeVisible();
  await expect(genres).toHaveValue("");
  await selected.click();
  await genres.fill(genre.toLowerCase());
  await genres.press("Enter");
  await expect(selected).toBeVisible();
  await page.getByLabel("Description", { exact: true }).fill("A journey at night.");
  const saved = page.waitForRequest((r) => r.method() === "PUT" && /\/library\/books\/\d+$/.test(r.url()));
  await page.getByRole("button", { name: "Save", exact: true }).click();
  expect((await saved).postDataJSON()).toMatchObject({ published_at: "2024-02-29", series_index: 3 });
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
  await page.getByRole("link", { name: "Library", exact: true }).click();
  await page.locator("#lib-q").fill(title);
  await page.getByRole("link", { name: title, exact: true }).click();
  await expect(page.getByText("A journey at night.")).toBeVisible();
  await page.getByRole("button", { name: "Add to favorites" }).click();
  await expect(page.getByRole("button", { name: "Favorite", exact: true })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await page.getByRole("button", { name: "Add to a collection" }).click();
  await page.getByLabel("Name a new collection").fill(collection);
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("button", { name: collection })).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("link", { name: "Collections", exact: true }).click();
  await page.getByRole("link", { name: collection }).click();
  await expect(page.getByRole("link", { name: title, exact: true })).toBeVisible();
  const collectionPath = new URL(page.url()).pathname;
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(page.getByText("0 books", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Collections", exact: true }).click();
  await page.getByRole("link", { name: "Favorites" }).click();
  await expect(page.getByRole("link", { name: title, exact: true })).toBeVisible();
  await page.reload();
  await page.getByRole("link", { name: title, exact: true }).click();
  await expect(page.getByRole("button", { name: "Favorite", exact: true })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  const bookPath = new URL(page.url()).pathname;
  await checkScreens(page, baseURL, [bookPath, `${bookPath}/edit`, collectionPath], [320, 768, 1440]);
});
