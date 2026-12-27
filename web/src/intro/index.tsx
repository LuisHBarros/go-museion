import { useQuery } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { Auth } from "../Auth";
import { setupQuery } from "../api/client";
import { tr } from "../i18n";
import { Language } from "../ui/Language";
import { animateIntro } from "./animation";
import { Parts } from "./Parts";

export default function Intro() {
  const { data, error, refetch } = useQuery(setupQuery);
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const next = params.get("next");
  const [mode, setMode] = useState(next ? "login" : "");
  const intro = useCallback((node: HTMLDivElement | null) => (node ? animateIntro() : undefined), []);
  const setup = data?.needs_setup;
  const entryLabel = setup ? tr("Set up this library") : tr("Sign in");
  function button(float = false) {
    return (
      <button
        type="button"
        id={float ? "float" : undefined}
        className={float ? "pill float" : "pill"}
        disabled={!data && !error}
        data-open
        onClick={() => {
          if (error) void refetch();
          else setMode(setup ? "register" : "login");
        }}
      >
        <span>{error ? tr("Try again") : entryLabel}</span>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m9 5.500 6.500 6.500L9 18.500" />
        </svg>
      </button>
    );
  }
  function accountHint() {
    if (error) return error.message;
    if (setup) return tr("This library is new and has no accounts yet.");
    if (data?.registration_open) {
      return (
        <button type="button" className="under" data-open onClick={() => setMode("register")}>
          {tr("New here? Create an account")}
        </button>
      );
    }
    return data ? tr("No account? Ask the person who runs this library.") : "";
  }
  const foot = <p className="foot">{accountHint()}</p>;
  return (
    <div id="intro" ref={intro}>
      <header>
        <a className="brand" href="#top">
          {data?.server_name || "Museion"}
        </a>
        <Language />
        {data && !setup && (
          <button
            style={{ gridColumn: 3 }}
            type="button"
            className="under"
            id="top-in"
            data-open
            onClick={() => setMode("login")}
          >
            {tr("Sign in")}
          </button>
        )}
      </header>
      <main>
        <section className="hero" id="top">
          <canvas id="ink" width="280" height="220" />
          <h1>{tr("A quiet place for all the books you own.")}</h1>
          {button()}
          {foot}
        </section>
        <Parts />
        <section className="end">
          {button()}
          {foot}
        </section>
      </main>
      {button(true)}
      {mode && data && (
        <Auth
          setup={data}
          creating={setup || mode === "register"}
          cancel={() => setMode("")}
          done={() => navigate(next?.startsWith("/app/") ? next : "/app/", { replace: true })}
        />
      )}
    </div>
  );
}
