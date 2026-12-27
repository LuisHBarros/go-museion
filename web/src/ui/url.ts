export const filters = { author: "authors", genre: "genres", publisher: "publishers", series: "series" };
export function libraryURL(params: URLSearchParams) {
  const q = new URLSearchParams({ limit: "60" });
  for (const name of Object.keys(filters)) {
    const id = params.get(name);
    if (id) q.set(name + "_id", id);
  }
  const search = params.get("q")?.trim();
  if (search && [...search].length >= 2) q.set("q", search);
  const sort = params.get("sort") || (q.has("series_id") ? "series" : "");
  if (sort) q.set("sort", sort);
  for (const f of params.getAll("format").flatMap((x) => x.split(","))) if (f) q.append("format", f);
  return "/library/books?" + q;
}
