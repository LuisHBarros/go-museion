import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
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
  const [mode, set] = useState(next ? "login" : "");
  useEffect(animateIntro, []);
  const setup = data?.needs_setup;
  function button(float = false) {
    return (
      <button
        type="button"
        id={float ? "float" : undefined}
        className={float ? "pill float" : "pill"}
        disabled={!data && !error}
        data-open
        onClick={() => (error ? refetch() : set(setup ? "register" : "login"))}
      >
        <span>{error ? tr("Try again") : setup ? tr("Set up this library") : tr("Sign in")}</span>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m9 5.500 6.500 6.500L9 18.500" />
        </svg>
      </button>
    );
  }
  const foot = (
    <p className="foot">
      {error?.message ??
        (setup ? (
          tr("This library is new and has no accounts yet.")
        ) : data?.registration_open ? (
          <button type="button" className="under" data-open onClick={() => set("register")}>
            {tr("New here? Create an account")}
          </button>
        ) : data ? (
          tr("No account? Ask the person who runs this library.")
        ) : (
          ""
        ))}
    </p>
  );
  return (
    <div id="intro">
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
            onClick={() => set("login")}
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
          cancel={() => set("")}
          done={() => navigate(next?.startsWith("/app/") ? next : "/app/", { replace: true })}
        />
      )}
    </div>
  );
}
