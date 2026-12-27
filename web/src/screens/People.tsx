import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { meQuery, type Schema } from "../api/client";
import { refresh, report, send, toast, useDelayed, usePages } from "../ui/data";
import { Dialog, More, State } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

export default function People() {
  const me = useQuery(meQuery);
  const [q, set] = useState("");
  const [dialog, open] = useState<Schema["AdminUser"] | "new">();
  const [error, fail] = useState("");
  const list = usePages<Schema["AdminUser"]>("/admin/users?limit=60&q=" + encodeURIComponent(useDelayed(q)));
  const close = () => {
    open(undefined);
    fail("");
  };
  async function update(user: Schema["AdminUser"], field: string, value?: boolean | string) {
    if (
      !confirm(
        (field === "role"
          ? "Change the role of "
          : field === "disabled"
            ? value
              ? "Disable "
              : "Enable "
            : "Delete ") +
          user.username +
          "?",
      )
    )
      return;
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
  const title = dialog === "new" ? "Add a person" : "Reset password";
  return (
    <Rooms>
      <div className="above">
        <input
          className="finder"
          aria-label="Find a person"
          placeholder="Name or email"
          value={q}
          onChange={(e) => set(e.target.value)}
        />
        <button type="button" className="pill" onClick={() => open("new")}>
          Add a person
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
                    {user.role === "sudo" ? "Owner" : "Reader"}
                  </button>{" "}
                  ·{" "}
                  {user.disabled
                    ? "Disabled"
                    : user.last_login_at
                      ? "Last seen " + new Date(user.last_login_at).toLocaleDateString()
                      : "Never signed in"}
                </p>
                {me.data?.id === user.id ? (
                  <span>You</span>
                ) : (
                  <div className="actions">
                    <button type="button" className="under" onClick={() => open(user)}>
                      Reset password
                    </button>
                    <button
                      type="button"
                      className="under"
                      onClick={() => update(user, "disabled", !user.disabled)}
                    >
                      {user.disabled ? "Enable" : "Disable"}
                    </button>
                    <button type="button" className="under" onClick={() => update(user, "")}>
                      Delete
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
                toast("Saved.");
                void refresh("/admin/");
              } catch (e) {
                fail((e as Error).message);
              }
            }}
          >
            {dialog === "new" ? (
              <>
                <div className="f">
                  <label>
                    Username
                    <input name="username" required minLength={4} maxLength={64} />
                  </label>
                </div>
                <div className="f">
                  <label>
                    Email
                    <input type="email" name="email" required maxLength={254} />
                  </label>
                </div>
                <div className="f">
                  <label>
                    Role
                    <select name="role">
                      <option value="user">Reader</option>
                      <option value="sudo">Owner</option>
                    </select>
                  </label>
                </div>
              </>
            ) : (
              <p>{dialog.username}</p>
            )}
            <div className="f">
              <label>
                New password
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
              Save
            </button>
          </form>
        </Dialog>
      )}
    </Rooms>
  );
}
