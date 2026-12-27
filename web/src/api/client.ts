import { QueryClient, queryOptions } from "@tanstack/react-query";
import createClient from "openapi-fetch";
import { serverMessage, tr } from "../i18n";
import type { components, paths } from "./schema";
export type Schema = components["schemas"];
declare const __PDF_ASSETS__: string;
export const pdfAssets = __PDF_ASSETS__;
export const queryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 30000, retry: false } },
});
export class ApiError extends Error {
  constructor(
    public status: number,
    public said: string,
    public retryAfter?: number,
  ) {
    super(said);
  }
}

let renewal: Promise<void> | undefined;
export function renew() {
  if (!renewal) {
    renewal = new Promise<void>((resolve, reject) => {
      window.dispatchEvent(new CustomEvent("signin", { detail: { resolve, reject } }));
    }).finally(() => {
      renewal = undefined;
    });
  }
  return renewal;
}

export async function request(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers);
  const method = init.method?.toUpperCase() ?? "GET";
  if (method !== "GET") headers.set("X-Museion-Client", "web");
  if (typeof init.body === "string" && !headers.has("Content-Type"))
    headers.set("Content-Type", "application/json");
  let retried = false,
    renewed = false;
  for (;;) {
    let response: Response;
    try {
      response = await fetch(path, { ...init, headers, mode: "same-origin" });
    } catch (error) {
      if (init.signal?.aborted) throw error;
      throw new ApiError(0, tr("Cannot reach the library. Try again."));
    }
    if (response.ok) return response;
    const { status } = response;
    const delay = Number(response.headers.get("Retry-After") ?? 1);
    const said = (await response.json().catch(() => null))?.error;
    if (
      status === 401 &&
      !renewed &&
      !["/auth/login", "/auth/password", "/auth/register", "/auth/me", "/auth/logout"].includes(path)
    ) {
      renewed = true;
      await renew();
      init.signal?.throwIfAborted();
      continue;
    }
    if ((status === 429 || status === 503) && method === "GET" && !retried) {
      retried = true;
      await new Promise((resolve) => setTimeout(resolve, 1000 * delay));
      continue;
    }
    throw new ApiError(
      status,
      status === 403 && !path.startsWith("/auth/")
        ? tr("Only the owner can do this")
        : said
          ? serverMessage(said)
          : tr("The request failed. Try again."),
      delay,
    );
  }
}
export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await request(path, init);
  return response.status === 204 ? (undefined as T) : response.json();
}
const typed = createClient<paths>({
  baseUrl: globalThis.location?.origin ?? "http://localhost",
  fetch: async (req) =>
    request(new URL(req.url).pathname + new URL(req.url).search, {
      headers: req.headers,
      method: req.method,
      signal: req.signal,
      // Some browsers can read the JSON via text() without exposing Request.body.
      body: (await req.text()) || undefined,
    }),
});
export const setupQuery = queryOptions({
  queryKey: ["/setup"],
  queryFn: async () => (await typed.GET("/setup")).data!,
});
export const meQuery = queryOptions({
  queryKey: ["/auth/me"],
  staleTime: Infinity,
  queryFn: async () => (await typed.GET("/auth/me")).data!,
});
export async function login(body: Schema["LoginRequest"]) {
  await typed.POST("/auth/login", { body: { ...body, cookie: true } });
}
export async function register(body: Schema["RegisterRequest"]) {
  await typed.POST("/auth/register", { body });
  await queryClient.invalidateQueries({ queryKey: setupQuery.queryKey });
}
export async function logout() {
  try {
    await typed.POST("/auth/logout");
  } catch (e) {
    if (!(e instanceof ApiError && e.status === 401)) throw e;
  }
  queryClient.clear();
  window.location.replace("/");
}

// The collection picker and annotation lists must include items beyond the API's page limit.
export function allPages<T extends { items: unknown[]; total: number }>(path: string) {
  return queryOptions({
    queryKey: [path],
    queryFn: async ({ signal }) => {
      const list = await api<T>(path, { signal });
      while (list.items.length < list.total) {
        const next = await api<T>(path + "&offset=" + list.items.length, { signal });
        if (!next.items.length) break;
        list.items.push(...next.items);
      }
      return list;
    },
  });
}
