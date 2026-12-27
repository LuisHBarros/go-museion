import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { meQuery, queryClient, type Schema } from "../api/client";
import { bookCount, locale, tr } from "../i18n";
import { report, send, toast, useData } from "../ui/data";
import { Shelf, State } from "../ui/parts";
import "../styles/account.css";
export default function Account() {
  const me = useQuery(meQuery);
  const reading = useData<Schema["ReadingList"]>("/me/reading?status=in_progress&limit=1");
  const done = useData<Schema["ReadingList"]>("/me/reading?status=finished&limit=24");
  const loved = useData<Schema["BookSummaryList"]>("/me/favorites?limit=1");
  const kept = useData<Schema["CollectionList"]>("/collections?limit=1");
  const user = me.data;
  if (!user) return <State query={me} />;
  return (
    <main id="screen-account">
      <div className="ask own">
        <h1>{user.username}</h1>
        <p className="since">
          {user.email}
          {tr(", here since")}{" "}
          {new Date(user.created_at).toLocaleDateString(locale, { month: "long", year: "numeric" })}.{" "}
          {user.role === "sudo" ? tr("Owner") : tr("Reader")}
        </p>
        <p className="tale">
          {tr("You are reading")} <Link to="/app/">{bookCount(reading.data?.total ?? 0)}</Link>
          {tr(", have finished")} {done.data?.total ?? 0}
          {tr(", gave a heart to")} <Link to="/app/favorites">{bookCount(loved.data?.total ?? 0)}</Link>{" "}
          {tr("and keep")}{" "}
          <Link to="/app/collections">
            {kept.data?.total ?? 0} {tr(kept.data?.total === 1 ? "collection" : "collections")}
          </Link>
          .
        </p>
      </div>
      {!!done.data?.total && (
        <section className="part-of">
          <h2>{tr("Books you finished")}</h2>
          <Shelf books={done.data.items.map((item) => item.book)} />
        </section>
      )}
      <section className="part-of">
        <h2>{tr("Appearance")}</h2>
        <p className="tale">
          {tr("Show Museion")}{" "}
          <select
            className="said"
            aria-label={tr("Appearance")}
            defaultValue={document.documentElement.dataset.theme ?? ""}
            onChange={(e) => {
              const value = e.target.value;
              document.documentElement.dataset.theme = value;
              try {
                if (value) localStorage.setItem("theme", value);
                else localStorage.removeItem("theme");
              } catch {
                /* private browsing */
              }
            }}
          >
            <option value="">{tr("like this device")}</option>
            <option value="light">{tr("in light")}</option>
            <option value="dark">{tr("in dark")}</option>
          </select>
          .
        </p>
      </section>
      <section className="part-of two">
        <div>
          <h2>{tr("Password")}</h2>
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              const form = e.currentTarget;
              try {
                await send("/auth/password", "POST", Object.fromEntries(new FormData(form)));
                form.reset();
                toast(tr("Password changed."));
              } catch (error) {
                report(error);
              }
            }}
          >
            <input hidden autoComplete="username" readOnly value={user.username} />
            <div className="f">
              <label>
                {tr("Current password")}{" "}
                <input required name="current_password" type="password" autoComplete="current-password" />
              </label>
            </div>
            <div className="f">
              <label>
                {tr("New password")}{" "}
                <input
                  required
                  name="new_password"
                  type="password"
                  autoComplete="new-password"
                  minLength={6}
                  maxLength={256}
                />
              </label>
              <p className="hint">
                {tr("Use at least six characters including a letter, digit and symbol.")}
              </p>
            </div>
            <button type="submit" className="pill">
              {tr("Change password")}
            </button>
          </form>
        </div>
        <div>
          <h2>{tr("Signed in")}</h2>
          <p className="plainly">
            {tr("Lost a phone, or used someone else’s computer? End every session at once.")}
          </p>
          <button
            type="button"
            className="under"
            onClick={async () => {
              if (!confirm(tr("Sign out everywhere, including this device?"))) return;
              try {
                await send("/auth/sessions", "DELETE");
                queryClient.clear();
                location.replace("/");
              } catch (e) {
                report(e);
              }
            }}
          >
            {tr("Sign out on every device")}
          </button>
        </div>
      </section>
    </main>
  );
}
