import { useCopy } from "./i18n";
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

  return <GlobalError reset={reset}/>;
}

export function GlobalError({ reset }: { reset: () => void }) {
  const { c } = useCopy();
  return <main className="message wrap">
    <IconAlert size={32} className="text-danger" />
    <h1>{c.loadError}</h1>
    <div className="flex flex-wrap justify-center gap-3">
      <Button variant="primary" icon={<IconRefresh />} onClick={reset}>{c.retry}</Button>
      <Link href="/" className="btn btn-secondary">{c.return}</Link>
    </div>
  </main>;
}
