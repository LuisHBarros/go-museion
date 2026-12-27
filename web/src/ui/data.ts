import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";
import { api, meQuery, queryClient } from "../api/client";
import { tr } from "../i18n";
export const useOwner = () => useQuery(meQuery).data?.role === "sudo";
export function useData<T>(path: string, enabled = true, staleTime = 30000) {
  return useQuery({ queryKey: [path], queryFn: () => api<T>(path), enabled, staleTime });
}
export function usePages<T>(path: string, enabled = true) {
  return useInfiniteQuery({
    queryKey: [path, "pages"],
    enabled,
    initialPageParam: 0,
    queryFn: ({ pageParam }) => api<{ items: T[]; total: number }>(path + "&offset=" + pageParam),
    getNextPageParam: (page, _, offset) =>
      page.items.length && offset + page.items.length < page.total ? offset + page.items.length : undefined,
  });
}
export function toast(message: string) {
  window.dispatchEvent(new CustomEvent("toast", { detail: message }));
}
export function refresh(...paths: string[]) {
  return queryClient.invalidateQueries({
    predicate: (q) => paths.some((path) => String(q.queryKey[0]).startsWith(path)),
  });
}
export function send<T>(path: string, method: string, body?: unknown) {
  return api<T>(path, { method, body: body instanceof FormData ? body : JSON.stringify(body) });
}
export function report(e: unknown) {
  toast(e instanceof Error ? e.message : tr("Something went wrong. Please try again."));
}
export function useDelayedSearch() {
  const [text, setText] = useState("");
  const [query, setQuery] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const input = useCallback((node: HTMLInputElement | null) => {
    if (node) return () => clearTimeout(timer.current);
  }, []);
  function change(value: string) {
    setText(value);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setQuery(value.trim()), 220);
  }
  return { text, query, input, change };
}
