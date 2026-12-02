import { Component, useEffect, type ReactNode } from "react";
import Link from "@/components/link";
import { Button } from "@/components/ui";
import { IconAlert, IconRefresh } from "@/components/icons";

/**
 * What Next's `error.tsx` and `global-error.tsx` did, for a React app with no framework
 * around it: one boundary per level. A page that throws gets the error panel inside the
 * header and footer; if the frame itself throws, the bare screen below, styled inline
 * because by then nothing else can be trusted to have loaded.
 */
interface BoundaryProps {
  fallback: (reset: () => void, error: Error) => ReactNode;
  children: ReactNode;
}

export class ErrorBoundary extends Component<BoundaryProps, { error: Error | null }> {
  state: { error: Error | null } = { error: null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  reset = () => this.setState({ error: null });

  render() {
    if (this.state.error) return this.props.fallback(this.reset, this.state.error);
    return this.props.children;
  }
}

export function PageError({ error, reset }: { error: Error; reset: () => void }) {
  useEffect(() => {
    console.error("Pixelforge error:", error);
  }, [error]);

  return (
    <main className="grid flex-1 place-items-center px-4 py-16">
      <div className="panel pop w-full max-w-md p-8 text-center">
        <span className="mx-auto grid size-14 place-items-center rounded-2xl bg-danger/12 text-danger">
          <IconAlert size="1.6rem" />
        </span>
        <h1 className="mt-5 text-2xl font-semibold">Something went wrong</h1>
        <p className="mt-2 text-sm leading-relaxed text-ink-2">{error.message || "An unexpected error occurred while loading."}</p>
        <div className="mt-6 flex justify-center gap-2">
          <Button variant="primary" icon={<IconRefresh />} onClick={reset}>Try again</Button>
          <Link href="/" className="btn btn-secondary">Go home</Link>
        </div>
      </div>
    </main>
  );
}

export function GlobalError({ reset }: { reset: () => void }) {
  return (
    <div
      style={{
        position: "fixed",
        inset: 0,
        minHeight: "100vh",
        display: "grid",
        placeItems: "center",
        background: "#0b0d14",
        color: "#edf0f7",
        fontFamily: "system-ui, sans-serif",
        padding: "2rem",
      }}
    >
      <main style={{ maxWidth: "24rem", textAlign: "center" }}>
        <p style={{ fontSize: "0.8rem", letterSpacing: "0.14em", textTransform: "uppercase", opacity: 0.65 }}>
          500
        </p>
        <h1 style={{ fontSize: "1.45rem", fontWeight: 600, margin: "0.5rem 0 0.6rem" }}>
          Something went wrong
        </h1>
        <p style={{ fontSize: "0.95rem", opacity: 0.78, margin: "0 0 1.5rem" }}>
          An unexpected error occurred while loading Pixelforge.
        </p>
        <div style={{ display: "flex", gap: "0.75rem", justifyContent: "center" }}>
          <button
            type="button"
            onClick={reset}
            style={{
              padding: "0.6rem 1.1rem",
              borderRadius: "0.65rem",
              border: "none",
              background: "#45e0f5",
              color: "#04121a",
              fontWeight: 600,
              cursor: "pointer",
            }}
          >
            Try again
          </button>
          <a
            href="/"
            style={{
              padding: "0.6rem 1.1rem",
              borderRadius: "0.65rem",
              border: "1px solid rgba(255,255,255,0.2)",
              color: "#edf0f7",
              textDecoration: "none",
            }}
          >
            Go home
          </a>
        </div>
      </main>
    </div>
  );
}
