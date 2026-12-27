import { expect, test } from "@playwright/test";
import { signIn } from "./session";

test.use({ locale: "pt-BR", viewport: { width: 375, height: 800 } });
test("language follows the browser and persists across navigation and login", async ({ page }) => {
  async function expectFlags() {
    const flags = page.locator(".language-list img");
    await expect(flags).toHaveCount(3);
    for (const [index, country] of ["us", "br", "es"].entries()) {
      await expect(flags.nth(index)).toHaveAttribute("src", new RegExp(`/${country}-`));
      await expect
        .poll(() => flags.nth(index).evaluate((img: HTMLImageElement) => img.naturalWidth))
        .toBeGreaterThan(0);
    }
  }
  await page.goto("/");
  await expect(page.locator("html")).toHaveAttribute("lang", "pt-BR");
  await expect(page.locator("h1")).toHaveText("Um lugar tranquilo para todos os seus livros.");
  await page.getByRole("button", { name: "Idioma: Português" }).click();
  await expect(page.getByRole("menuitemradio", { name: "Português" })).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await expectFlags();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(page.locator("html")).toHaveAttribute("lang", "es");
  await expect(page.locator("h1")).toHaveText("Un lugar tranquilo para todos tus libros.");
  await page.locator(".hero button.pill").click();
  await expect(page.getByLabel("Nombre de usuario")).toBeVisible();
  await signIn(page);
  await page.goto("/app/library?q=Technical");
  await expect(page.locator("#lib-q")).toHaveValue("Technical");
  await expect(page.locator("#lib-q")).toHaveAttribute("placeholder", "Título, autor, serie o editorial");
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  await page.locator(".who").click();
  const languages = page.getByRole("button", { name: "Idioma: Español" });
  await languages.click();
  await expectFlags();
  await page.keyboard.press("Escape");
  await expect(languages).toBeFocused();
  await languages.click();
  await page.getByRole("menuitemradio", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("#lib-q")).toHaveValue("Technical");
  await page.reload();
  await expect(page.locator("#lib-q")).toHaveAttribute("placeholder", "Title, author, series or publisher");
});
