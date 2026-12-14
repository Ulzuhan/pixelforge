import { accountLink, useCopy } from "@/app/i18n";
import { useEffect, useState, type ReactNode } from "react";
import { IconArrow } from "./icons";

type SessionState =
  | { kind: "continue"; name: string }
  | { kind: "pending" | "requestable" | "invite_only"; name: string; accountUrl: string };

const SIGNED_OUT_KEY = "kc_signed_out";
const ATTEMPTED_KEY = "kc_sso_attempted";
const COOLDOWN_MS = 60_000;

function readStorage(key: string): string | null {
  try {
    return window.sessionStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStorage(key: string, value: string): void {
  try {
    window.sessionStorage.setItem(key, value);
  } catch {}
}

function clearStorage(key: string): void {
  try {
    window.sessionStorage.removeItem(key);
  } catch {}
}

export function LandingSession({
  sessionUrl,
  loginHref = "/api/auth/login",
  signedOut = false,
  signinError = false,
  children,
}: {
  sessionUrl?: string | null;
  loginHref?: string;
  /** Go saw `?signed_out=1` on this request (the URL is still cleaned here). */
  signedOut?: boolean;
  /** Go saw `?error=signin` on this request. */
  signinError?: boolean;
  children: ReactNode;
}) {
  const { c, lang, text } = useCopy();
  const [state, setState] = useState<SessionState | null>(null);

  useEffect(() => {
    if (!sessionUrl) return;
    let cancelled = false;

    const url = new URL(window.location.href);
    if (signedOut) writeStorage(SIGNED_OUT_KEY, "1");
    if (url.searchParams.get("signed_out") === "1") {
      writeStorage(SIGNED_OUT_KEY, "1");
      url.searchParams.delete("signed_out");
      window.history.replaceState(null, "", url.pathname + url.search + url.hash);
    }

    const failed = signinError || url.searchParams.has("error");
    const attemptedAt = Number(readStorage(ATTEMPTED_KEY) || "0");
    const suppressed =
      failed ||
      readStorage(SIGNED_OUT_KEY) === "1" ||
      (Number.isFinite(attemptedAt) && attemptedAt > 0 && Date.now() - attemptedAt < COOLDOWN_MS);

    const signal =
      typeof AbortSignal !== "undefined" && typeof AbortSignal.timeout === "function"
        ? AbortSignal.timeout(4000)
        : undefined;

    fetch(sessionUrl, { credentials: "include", cache: "no-store", signal })
      .then((r) => (r.ok ? r.json() : null))
      .then(
        (
          s: {
            signed_in?: boolean;
            name?: string;
            tool_access?: string;
            account_url?: string;
          } | null
        ) => {
          if (cancelled || !s?.signed_in) return;
          const name = String(s.name || "").slice(0, 40);
          const accountUrl =
            typeof s.account_url === "string" && s.account_url
              ? s.account_url
              : new URL("/", sessionUrl).toString();

          if (s.tool_access === "granted") {
            if (!suppressed) {
              writeStorage(ATTEMPTED_KEY, String(Date.now()));
              window.location.replace(loginHref);
              return;
            }
            setState({ kind: "continue", name });
            return;
          }

          if (
            s.tool_access === "pending" ||
            s.tool_access === "requestable" ||
            s.tool_access === "invite_only"
          ) {
            setState({ kind: s.tool_access, name, accountUrl });
          }
        }
      )
      .catch(() => {});

    return () => {
      cancelled = true;
    };
  }, [sessionUrl, loginHref, signedOut, signinError]);

  if (!state) return <>{children}</>;

  const clearSuppression = () => {
    clearStorage(SIGNED_OUT_KEY);
    clearStorage(ATTEMPTED_KEY);
  };

  const name = state.name || text("myAccount");
  const note = state.kind === "pending" ? c.waiting : state.kind === "invite_only" ? c.invitation : "";
  return <div className="access">
    {state.kind === "continue" ?
      <a href={loginHref} onClick={clearSuppression} className="btn btn-primary btn-lg">{c.resume} {name} <IconArrow /></a>
      : <>
        <a href={accountLink(state.accountUrl, lang) ?? undefined} className="btn btn-primary btn-lg">
          {c[state.kind]} <IconArrow />
        </a>
        <p>{c.signedIn} {name}{note && " · " + note}</p>
      </>}
  </div>;
}
