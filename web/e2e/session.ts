import type { Page } from "@playwright/test";
export const owner = {
  username: "bookowner",
  password: "Reading!42",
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
