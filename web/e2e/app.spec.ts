import { expect, test } from "@playwright/test";
import { checkScreens } from "./screens";
import { owner, signIn } from "./session";

test("first account, logout, closed registration and return to a protected page", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("h1")).toHaveText("A quiet place for all the books you own.");
  if ((await (await page.request.get("/setup")).json()).needs_setup) {
    await page.locator(".hero button.pill").click();
    await page.getByLabel("Setup token").fill(owner.setup_token);
    await page.getByLabel("Username").fill(owner.username);
    await page.getByLabel("Email").fill(owner.email);
    await page.getByLabel("Password", { exact: true }).fill(owner.password);
    await page.getByRole("button", { name: "Create first account" }).click();
    await expect(page).toHaveURL(/\/app\/$/);
    await page.locator(".who").click();
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page).toHaveURL(/\/$/);
  }
  await expect(page.locator(".hero .foot")).toContainText("No account?");
  await page.goto("/app/library?q=alice");
  await page.getByLabel("Username").fill(owner.username);
  await page.getByLabel("Password", { exact: true }).fill(owner.password);
  await page.locator("dialog [type=submit]").click();
  await expect(page).toHaveURL(/\/app\/library\?q=alice$/);
  await expect(page.locator("#lib-q")).toHaveValue("alice");
});
for (const width of [320, 768, 1440]) {
  test("screens at " + width, async ({ page, baseURL }) => {
    test.setTimeout(120000);
    await signIn(page);
    await checkScreens(
      page,
      baseURL,
      [
        "/",
        "/app/",
        "/app/library",
        "/app/collections",
        "/app/favorites",
        "/app/account",
        "/app/admin",
        "/app/admin/people",
        "/app/admin/settings",
        "/app/admin/history",
      ],
      [width],
    );
  });
}

test("Home and Library each need at most three API calls on a cold load", async ({ page }) => {
  await signIn(page);
  const paths: string[] = [];
  page.on("request", (request) => {
    if (request.resourceType() === "fetch") paths.push(new URL(request.url()).pathname);
  });
  for (const screen of ["home", "library"]) {
    paths.length = 0;
    await page.goto(screen === "home" ? "/app/" : "/app/library");
    await expect(page.locator("#screen-" + screen)).toBeVisible();
    await expect.poll(() => paths.includes("/library/books")).toBe(true);
    expect(paths).toContain("/auth/me");
    expect(paths.length).toBeLessThanOrEqual(3);
  }
});
