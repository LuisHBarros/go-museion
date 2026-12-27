import { createBrowserRouter, Link, type LoaderFunctionArgs, redirect, useRouteError } from "react-router";
import { ApiError, allPages, api, meQuery, queryClient, setupQuery } from "./api/client";
import { tr } from "./i18n";
import { libraryURL } from "./ui/url";

function Missing() {
  return (
    <main className="problem">
      <h1>{tr("This page is not in the library")}</h1>
      <Link to="/app/">{tr("Back to Home")}</Link>
    </main>
  );
}
function Failure() {
  const error = useRouteError();
  if (error instanceof ApiError && error.status === 404) return <Missing />;
  return (
    <main className="problem">
      <h1>{error instanceof ApiError ? error.message : tr("Unable to open this page")}</h1>
      <button type="button" className="under" onClick={() => location.reload()}>
        {tr("Try again")}
      </button>
    </main>
  );
}
async function session({ request }: LoaderFunctionArgs) {
  try {
    return await queryClient.ensureQueryData(meQuery);
  } catch (e) {
    if (!(e instanceof ApiError && e.status === 401)) throw e;
    const url = new URL(request.url);
    throw redirect("/?next=" + encodeURIComponent(url.pathname + url.search));
  }
}
function prefetch(...paths: string[]) {
  for (const path of paths) {
    if (path.endsWith("?limit=200")) void queryClient.prefetchQuery(allPages(path));
    else
      void queryClient.prefetchQuery({
        queryKey: [path],
        queryFn: async () => {
          try {
            return await api(path);
          } catch (error) {
            if (path.endsWith("/progress") && error instanceof ApiError && error.status === 404) return null;
            throw error;
          }
        },
      });
  }
}
const screens = import.meta.glob<{ default: React.ComponentType }>("./screens/*.tsx");
function screen(name: string, path: string, load?: (args: LoaderFunctionArgs) => void) {
  return {
    path,
    lazy: async () => ({ Component: (await screens["./screens/" + name + ".tsx"]()).default }),
    loader: async (args: LoaderFunctionArgs) => {
      const user = await session(args);
      if ((path.startsWith("admin") || name === "Edit") && user.role !== "sudo")
        throw new ApiError(403, tr("Only the owner can do this"));
      load?.(args);
      return null;
    },
  };
}
export const router = createBrowserRouter([
  {
    path: "/",
    lazy: async () => ({ Component: (await import("./intro")).default }),
    loader: () => {
      void queryClient.prefetchQuery(setupQuery);
      return null;
    },
    ErrorBoundary: Failure,
  },
  {
    path: "/app",
    loader: session,
    ErrorBoundary: Failure,
    children: [
      {
        path: "books/:id/read",
        lazy: async () => ({ Component: (await import("./reader")).default }),
        loader: async (args) => {
          await session(args);
          const path = "/library/books/" + args.params.id;
          prefetch(path, path + "/progress", path + "/bookmarks?limit=200");
          return null;
        },
      },
      {
        lazy: async () => ({ Component: (await import("./screens/Shell")).default }),
        children: [
          screen("Home", "", () =>
            prefetch("/me/reading?status=in_progress&limit=9", "/library/books?sort=newest&limit=12"),
          ),
          screen("Library", "library", ({ request }) => {
            const path = libraryURL(new URL(request.url).searchParams);
            void queryClient.prefetchInfiniteQuery({
              queryKey: [path, "pages"],
              initialPageParam: 0,
              getNextPageParam: () => undefined,
              queryFn: () => api(path + "&offset=0"),
            });
          }),
          screen("Book", "books/:id", ({ params }) => {
            const path = "/library/books/" + params.id;
            prefetch(
              path,
              path + "/progress",
              path + "/bookmarks?limit=200",
              "/me/favorites/ids?book_id=" + params.id,
            );
          }),
          screen("Edit", "books/:id/edit", ({ params }) => prefetch("/library/books/" + params.id)),
          screen("Collections", "collections", () =>
            prefetch("/collections?limit=200", "/me/favorites?limit=4"),
          ),
          screen("Collection", "collections/:id"),
          screen("Favorites", "favorites"),
          screen("Account", "account"),
          screen("Admin", "admin"),
          screen("People", "admin/people"),
          screen("Settings", "admin/settings"),
          screen("History", "admin/history"),
          { path: "*", Component: Missing },
        ],
      },
    ],
  },
]);
