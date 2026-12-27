import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { meQuery, type Schema } from "../api/client";
import { locale, tr } from "../i18n";
import { refresh, report, send, toast, useDelayedSearch, usePages } from "../ui/data";
import { Dialog, More, State } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

function activity(user: Schema["AdminUser"]) {
  if (user.disabled) return tr("Disabled");
  if (!user.last_login_at) return tr("Never signed in");
  return tr("Last seen ") + new Date(user.last_login_at).toLocaleDateString(locale);
}
export default function People() {
  const me = useQuery(meQuery);
  const { text: q, query, input, change } = useDelayedSearch();
  const [dialog, setDialog] = useState<Schema["AdminUser"] | "new">();
  const [error, setError] = useState("");
  const list = usePages<Schema["AdminUser"]>("/admin/users?limit=60&q=" + encodeURIComponent(query));
  const close = () => {
    setDialog(undefined);
    setError("");
  };
  async function update(user: Schema["AdminUser"], field: string, value?: boolean | string) {
    let prompt = tr("Delete ");
    if (field === "role") prompt = tr("Change the role of ");
    if (field === "disabled") prompt = value ? tr("Disable ") : tr("Enable ");
    if (!confirm(`${prompt}${user.username}?`)) return;
    try {
      await send(
        "/admin/users/" + user.id + (field ? "/" + field : ""),
        field ? "PUT" : "DELETE",
        field ? { [field]: value } : undefined,
      );
      void refresh("/admin/");
    } catch (error) {
      report(error);
    }
  }
  const title = dialog === "new" ? tr("Add a person") : tr("Reset password");
  return (
    <Rooms>
      <div className="above">
        <input
          className="finder"
          aria-label={tr("Find a person")}
          placeholder={tr("Name or email")}
          value={q}
          ref={input}
          onChange={(e) => change(e.target.value)}
        />
        <button type="button" className="pill" onClick={() => setDialog("new")}>
          {tr("Add a person")}
        </button>
      </div>
      {!list.data ? (
        <State query={list} />
      ) : (
        <ul className="people">
          {list.data.pages
            .flatMap((page) => page.items)
            .map((user) => (
              <li key={user.id} className={user.disabled ? "off" : ""}>
                <div>
                  <b>{user.username}</b>
                  <small>{user.email}</small>
                </div>
                <p className="tale">
                  <button
                    type="button"
                    disabled={me.data?.id === user.id}
                    onClick={() => update(user, "role", user.role === "sudo" ? "user" : "sudo")}
                  >
                    {user.role === "sudo" ? tr("Owner") : tr("Reader")}
                  </button>{" "}
                  · {activity(user)}
                </p>
                {me.data?.id === user.id ? (
                  <span>{tr("You")}</span>
                ) : (
                  <div className="actions">
                    <button type="button" className="under" onClick={() => setDialog(user)}>
                      {tr("Reset password")}
                    </button>
                    <button
                      type="button"
                      className="under"
                      onClick={() => update(user, "disabled", !user.disabled)}
                    >
                      {user.disabled ? tr("Enable") : tr("Disable")}
                    </button>
                    <button type="button" className="under" onClick={() => update(user, "")}>
                      {tr("Delete")}
                    </button>
                  </div>
                )}
              </li>
            ))}
        </ul>
      )}
      <More query={list} />
      {dialog && (
        <Dialog title={title} close={close}>
          <h2>{title}</h2>
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              try {
                await send(
                  dialog === "new" ? "/admin/users" : "/admin/users/" + dialog.id + "/password",
                  "POST",
                  Object.fromEntries(new FormData(e.currentTarget)),
                );
                close();
                toast(tr("Saved."));
                void refresh("/admin/");
              } catch (e) {
                setError((e as Error).message);
              }
            }}
          >
            {dialog === "new" ? (
              <>
                <div className="f">
                  <label>
                    {tr("Username")} <input name="username" required minLength={4} maxLength={64} />
                  </label>
                </div>
                <div className="f">
                  <label>
                    {tr("Email")} <input type="email" name="email" required maxLength={254} />
                  </label>
                </div>
                <div className="f">
                  <label>
                    {tr("Role")}{" "}
                    <select name="role">
                      <option value="user">{tr("Reader")}</option>
                      <option value="sudo">{tr("Owner")}</option>
                    </select>
                  </label>
                </div>
              </>
            ) : (
              <p>{dialog.username}</p>
            )}
            <div className="f">
              <label>
                {tr("New password")}{" "}
                <input
                  type="password"
                  name="password"
                  autoComplete="new-password"
                  required
                  minLength={6}
                  maxLength={256}
                />
              </label>
            </div>
            <p role="alert" className="err">
              {error}
            </p>
            <button type="submit" className="pill">
              {tr("Save")}
            </button>
          </form>
        </Dialog>
      )}
    </Rooms>
  );
}
