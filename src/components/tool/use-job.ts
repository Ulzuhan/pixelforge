import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { Mode, RemoveBgSettings, VectorizeSettings } from "./settings";
import { baseName, imageDims, svgInfo } from "./format";
import { requestImage, type Phase, type JobError } from "./request";

export type JobStatus = "idle" | Phase | "done" | "error";
export function isBusy(status: JobStatus): status is Phase {
  return status !== "idle" && status !== "done" && status !== "error";
}

export interface JobResult {
  mode: Mode;
  blob: Blob;
  url: string;
  kind: "png" | "svg";
  filename: string;
  width?: number;
  height?: number;
  paths?: number;
  bytes: number;
  ms: number;
  /** Con qué ajustes se hizo, para saber si los de ahora son otros. */
  settings: RemoveBgSettings | VectorizeSettings;
}

interface JobState {
  status: JobStatus;
  /** Progreso de la subida, 0–1. */
  progress: number;
  startedAt: number | null;
  result: JobResult | null;
  error: JobError | null;
}

const IDLE: JobState = { status: "idle", progress: 0, startedAt: null, result: null, error: null };

export interface RunArgs {
  file: File;
  mode: Mode;
  fields: Record<string, string>;
  settings: RemoveBgSettings | VectorizeSettings;
}

export function useJob() {
  const [state, setState] = useState<JobState>(IDLE);
  const activeRef = useRef<AbortController | null>(null);
  // Also covers the gap before React commits the busy state, and result decoding.
  const isRunning = useCallback(() => activeRef.current !== null, []);
  const previousUrl = state.result?.url ?? null;

  const run = useCallback(
    async ({ file, mode, fields, settings }: RunArgs) => {
      if (activeRef.current) return;
      if (previousUrl) URL.revokeObjectURL(previousUrl);

      const startedAt = Date.now();
      setState({ status: "uploading", progress: 0, startedAt, result: null, error: null });

      const ac = new AbortController();
      activeRef.current = ac;
      const outcome = await requestImage(file, mode, fields, ac.signal, (status, progress) => {
        if (activeRef.current === ac) setState(s => ({ ...s, status, progress }));
      });
      if (activeRef.current !== ac) return;
      if (!("blob" in outcome)) {
        activeRef.current = null;
        setState("error" in outcome
          ? { ...IDLE, status: "error", startedAt, error: outcome.error }
          : IDLE);
        return;
      }
      const { blob } = outcome;
      const kind: JobResult["kind"] = mode === "vectorize" ? "svg" : "png";
      const url = URL.createObjectURL(blob);
      const result: JobResult = {
        mode,
        blob,
        url,
        kind,
        filename: `${baseName(file.name)}${mode === "removebg" ? "-nobg.png" : ".svg"}`,
        bytes: blob.size,
        ms: Date.now() - startedAt,
        settings,
      };
      try {
        if (kind === "png") {
          Object.assign(result, await imageDims(url));
        } else {
          Object.assign(result, svgInfo(await blob.text()));
        }
      } catch {
        // Sin dimensiones se puede vivir; sin resultado, no.
      }
      // The file or mode may have changed while the image was decoded.
      if (activeRef.current !== ac) {
        URL.revokeObjectURL(url);
        return;
      }
      activeRef.current = null;
      setState({ status: "done", progress: 1, startedAt, result, error: null });
    },
    [previousUrl]
  );

  const cancel = useCallback(() => {
    const active = activeRef.current;
    if (!active) return;
    activeRef.current = null;
    active.abort();
    setState(IDLE);
  }, []);

  const clear = useCallback(() => {
    // Resetting the view is never permission to stop a request.
    if (activeRef.current) return;
    if (previousUrl) URL.revokeObjectURL(previousUrl);
    setState(IDLE);
  }, [previousUrl]);

  const refine = useCallback((blob: Blob) => {
    if (!state.result || state.result.kind !== "png" || activeRef.current) return;
    const url = URL.createObjectURL(blob);
    URL.revokeObjectURL(state.result.url);
    setState({ ...state, result: { ...state.result, blob, bytes: blob.size, url } });
  }, [state]);

  useEffect(() => () => {
    const active = activeRef.current;
    activeRef.current = null;
    active?.abort();
  }, []);

  const busy = isBusy(state.status);
  return { ...state, busy, isRunning, run, cancel, clear, refine };
}

/* ── Un reloj que sólo corre mientras alguien lo mira ──────────────────── */
const listeners = new Set<() => void>();
let ticker: ReturnType<typeof setInterval> | null = null;
let last = 0;

function subscribe(cb: () => void) {
  listeners.add(cb);
  if (!ticker) {
    last = Date.now();
    ticker = setInterval(() => {
      last = Date.now();
      listeners.forEach((l) => l());
    }, 250);
  }
  return () => {
    listeners.delete(cb);
    if (listeners.size === 0 && ticker) {
      clearInterval(ticker);
      ticker = null;
    }
  };
}
const snapshot = () => last;
const serverSnapshot = () => 0;
const noop = () => () => {};

/** La hora, a cuartos de segundo, y sólo mientras `active`; 0 si no. */
export function useNow(active: boolean): number {
  return useSyncExternalStore(active ? subscribe : noop, active ? snapshot : serverSnapshot, serverSnapshot);
}
