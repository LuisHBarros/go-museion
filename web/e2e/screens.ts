import { expect, type Page } from "@playwright/test";

export async function checkScreens(
  page: Page,
  baseURL: string | undefined,
  paths: string[],
  widths: number[],
) {
  if (!baseURL) throw new Error("Missing Playwright base URL");
  const origin = new URL(baseURL).origin;
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => {
    if (m.type() === "error" && !m.text().includes("404")) errors.push(m.text());
  });
  page.on("request", (r) => {
    if (r.url().startsWith("http") && new URL(r.url()).origin !== origin) errors.push(r.url());
  });
  for (const width of widths) {
    await page.setViewportSize({ width, height: 820 });
    for (const colorScheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      for (const path of paths) {
        await page.goto(path);
        await expect(page.locator("main").first(), path).toBeVisible();
        await expect(page.locator(".problem"), path).toHaveCount(0);
        expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(
          width,
        );
      }
    }
  }
  expect(errors).toEqual([]);
}
