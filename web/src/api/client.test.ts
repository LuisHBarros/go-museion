import { afterEach, expect, it, vi } from "vitest";
import { allPages, api, login, queryClient, register } from "./client";

afterEach(() => {
  vi.unstubAllGlobals();
});
function answer(status: number) {
  return Response.json({ error: "Server message" }, { status, headers: { "Retry-After": "0" } });
}
it.each([400, 401, 403, 404, 409, 422, 500])("reports HTTP %d without retry", async (status) => {
  const fetch = vi.fn(async () => answer(status));
  vi.stubGlobal("fetch", fetch);
  await expect(api(status === 401 ? "/auth/login" : "/library/books")).rejects.toMatchObject({
    status,
    said: status === 403 ? "Only the owner can do this" : "Server message",
  });
  expect(fetch).toHaveBeenCalledTimes(1);
});
it.each([429, 503])("retries GET on %d once, leaves mutations alone", async (status) => {
  const fetch = vi.fn(async () => answer(status));
  vi.stubGlobal("fetch", fetch);
  await expect(api("/library/books")).rejects.toMatchObject({ status, retryAfter: 0 });
  expect(fetch).toHaveBeenCalledTimes(2);
  await expect(api("/collections", { method: "POST" })).rejects.toMatchObject({ status });
  expect(fetch).toHaveBeenCalledTimes(3);
});
it("reports a connection failure", async () => {
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError()));
  await expect(api("/setup")).rejects.toMatchObject({ status: 0 });
});
it("sends first-account JSON even when the browser exposes no request body stream", async () => {
  const account = {
    username: "reader",
    email: "reader@example.test",
    password: "Reading!42",
    setup_token: "test-token",
  };
  const fetch = vi.fn(async (_path: string, _init: RequestInit) => Response.json({}, { status: 201 }));
  vi.stubGlobal("fetch", fetch);
  const stream = vi.spyOn(Request.prototype, "body", "get").mockReturnValue(null);
  try {
    await register(account);
    expect(fetch).toHaveBeenCalledWith(
      "/auth/register",
      expect.objectContaining({ body: JSON.stringify(account) }),
    );
  } finally {
    stream.mockRestore();
  }
});
it("uses cookies and the web client header", async () => {
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    expect(path).toBe("/auth/login");
    expect(new Headers(init.headers).get("X-Museion-Client")).toBe("web");
    expect(JSON.parse(String(init.body))).toMatchObject({ cookie: true });
    return Response.json({});
  });
  await login({ username: "reader", password: "secret" });
});
it("loads annotations beyond the server page limit", async () => {
  const path = "/library/books/10/bookmarks?limit=200";
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ items: Array.from({ length: 200 }, (_, id) => ({ id })), total: 201 }),
    )
    .mockResolvedValueOnce(Response.json({ items: [{ id: 200 }], total: 201 }));
  vi.stubGlobal("fetch", fetch);
  const list = await queryClient.fetchQuery(allPages(path));
  expect(list.items).toHaveLength(201);
  expect(fetch.mock.calls[1][0]).toBe(path + "&offset=200");
  queryClient.clear();
});
