import { type SubmitEvent, useCallback, useState } from "react";
import { ApiError, login, meQuery, queryClient, register, type Schema } from "./api/client";
import { tr } from "./i18n";
import { formText } from "./ui/forms";

async function signIn(
  credentials: Schema["LoginRequest"],
  user: Schema["User"] | undefined,
  done: () => void,
) {
  await login(credentials);
  const account = await queryClient.fetchQuery({ ...meQuery, staleTime: 0 });
  if (user && user.id !== account.id) location.replace("/app/");
  else done();
}

function PasswordField({ fresh }: Readonly<{ fresh: boolean }>) {
  const [show, setShow] = useState(false);
  return (
    <div className="f">
      <label htmlFor="password">{tr("Password")}</label>
      <div className="box has-show">
        <input
          type={show ? "text" : "password"}
          id="password"
          name="password"
          autoComplete={fresh ? "new-password" : "current-password"}
          required
          minLength={fresh ? 6 : 1}
          maxLength={256}
        />
        <button type="button" className="show" aria-pressed={show} onClick={() => setShow(!show)}>
          {show ? tr("Hide") : tr("Show")}
        </button>
      </div>
      {fresh && (
        <p className="hint">{tr("Use at least six characters, including a letter, digit and symbol.")}</p>
      )}
    </div>
  );
}

export function Auth({
  setup,
  creating = false,
  done,
  cancel,
  user,
}: Readonly<{
  setup?: Schema["Setup"];
  creating?: boolean;
  done: () => void;
  cancel: () => void;
  user?: Schema["User"];
}>) {
  const dialog = useCallback((node: HTMLDialogElement | null) => node?.showModal(), []);
  const [fresh, setFresh] = useState(creating);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const first = setup?.needs_setup && fresh;
  async function submit(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const value = (key: string) => formText(data, key);
    const username = value("username").trim();
    const password = value("password");
    setBusy(true);
    setError("");
    try {
      if (fresh) {
        await register({
          username,
          password,
          email: value("email").trim(),
          setup_token: value("setup_token"),
        });
        setFresh(false);
      }
      await signIn({ username, password }, user, done);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : tr("Unable to sign in. Try again."));
    } finally {
      setBusy(false);
    }
  }
  const accountLabel = fresh ? tr("Create account") : tr("Sign in");
  const setupLabel = first ? tr("Create first account") : accountLabel;
  const submitLabel = busy ? tr("Please wait…") : setupLabel;
  const accountHeading = fresh ? tr("Create your account") : tr("Welcome back");
  const heading = first ? tr("Set up this library") : accountHeading;
  return (
    <dialog
      ref={dialog}
      id="auth"
      aria-labelledby="dlg-title"
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) cancel();
      }}
    >
      <button type="button" className="close" aria-label={tr("Close")} disabled={busy} onClick={cancel}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m6 6 12 12M18 6 6 18" />
        </svg>
      </button>
      <h2 id="dlg-title">{heading}</h2>
      {first && (
        <p id="dlg-intro">
          {tr("This first account manages the books, the settings and the other accounts.")}
        </p>
      )}
      {user && <p id="dlg-intro">{tr("Sign in again to continue where you left off.")}</p>}
      <form onSubmit={submit}>
        {error && (
          <p role="alert" className="alert">
            {error}
          </p>
        )}
        {first && setup.setup_token_required && (
          <div className="f">
            <label htmlFor="setup_token">{tr("Setup token")}</label>
            <input id="setup_token" name="setup_token" required autoComplete="off" />
            <p className="hint">
              {tr("Printed in the server log as")} <code>setup_token</code>.
            </p>
          </div>
        )}
        <div className="f">
          <label htmlFor="username">{tr("Username")}</label>
          <input
            id="username"
            name="username"
            readOnly={!!user}
            defaultValue={user?.username}
            autoComplete="username"
            required
            minLength={fresh ? 4 : 1}
            maxLength={64}
          />
        </div>
        {fresh && (
          <div className="f">
            <label htmlFor="email">{tr("Email")}</label>
            <input
              type="email"
              id="email"
              name="email"
              autoComplete="email"
              required
              minLength={10}
              maxLength={254}
            />
          </div>
        )}
        <PasswordField fresh={fresh} />
        <button type="submit" className="pill" disabled={busy}>
          {submitLabel}
        </button>
      </form>
      {!first && setup?.registration_open && (
        <p className="switch">
          <button
            type="button"
            className="under"
            disabled={busy}
            onClick={() => {
              setFresh(!fresh);
              setError("");
            }}
          >
            {fresh ? tr("Already registered? Sign in") : tr("New here? Create an account")}
          </button>
        </p>
      )}
    </dialog>
  );
}

type Renewal = { resolve: () => void; reject: (error: Error) => void };
export function SessionDialog() {
  const [pending, setPending] = useState<Renewal>();
  const listen = useCallback((node: HTMLSpanElement | null) => {
    if (!node) return;
    const handle = (e: Event) => setPending((e as CustomEvent<Renewal>).detail);
    window.addEventListener("signin", handle);
    return () => window.removeEventListener("signin", handle);
  }, []);
  return (
    <>
      <span hidden ref={listen} />
      {pending && (
        <Auth
          user={queryClient.getQueryData(meQuery.queryKey)}
          done={() => {
            pending.resolve();
            setPending(undefined);
          }}
          cancel={() => {
            pending.reject(new ApiError(401, tr("Please sign in to continue.")));
            setPending(undefined);
          }}
        />
      )}
    </>
  );
}
