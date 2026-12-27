import type { Page } from "@playwright/test";

const password = process.env.MUSEION_E2E_PASSWORD;
if (!password) throw new Error("Playwright configuration must initialize the test password.");

export const owner = {
  username: "bookowner",
  password,
  email: "owner@example.test",
  setup_token: "browser-test-token",
};
export async function signIn(page: Page) {
  const client = page.request;
  const headers = { "X-Museion-Client": "web" };
  if ((await (await client.get("/setup")).json()).needs_setup) {
    await client.post("/auth/register", { headers, data: owner, failOnStatusCode: true });
  }
  await client.post("/auth/login", {
    headers,
    data: { username: owner.username, password: owner.password, cookie: true },
    failOnStatusCode: true,
  });
}
