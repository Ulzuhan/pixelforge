import type { Mode } from "./settings";

export type Phase = "uploading" | "submitted" | "queued" | "processing";
export interface JobError {
  message: "expired" | "rejected" | "limit" | "busy" | "smaller" | "unreadable" | "offline" | "timeout" | "interrupted";
  status?: number;
  retryAt?: number;
  signIn?: boolean;
}

function describe(status: number, retryAfter: string | null): JobError {
  const now = Date.now();
  const deadline = retryAfter && /^\d+$/.test(retryAfter)
    ? now + Number(retryAfter) * 1000
    : Date.parse(retryAfter ?? "");
  const retryAt = Number.isFinite(deadline) && deadline > now ? deadline : undefined;
  switch (status) {
    case 401: return { status, signIn: true, message: "expired" };
    case 403: return { status, message: "rejected" };
    case 413: return { status, message: "smaller" };
    case 429: return { status, retryAt, message: "limit" };
    case 503: return { status, retryAt: retryAt ?? Date.now() + 30_000, message: "busy" };
    case 504: return { status, message: "timeout" };
    default: return { status, message: status >= 500 ? "interrupted" : "unreadable" };
  }
}

// No job history or result lookup. Stop polling as soon as Python starts.
// A slow or unavailable status channel must never cancel or repeat a POST.
function watch(id: string, update: (phase: Phase, progress: number) => void) {
  let closed = false;
  let current: AbortController | undefined;
  let timer = setTimeout(poll, 350);
  async function poll() {
    const controller = new AbortController();
    current = controller;
    const { signal } = controller;
    const deadline = setTimeout(() => controller.abort(), 5000);
    try {
      const response = await fetch("/api/job", {
        headers: { "X-PixelForge-Job": id }, cache: "no-store", redirect: "error", signal,
      });
      if (response.status === 200) {
        const { phase } = await response.json();
        if (closed) return;
        if (phase === "processing") {
          update("processing", 1);
          return;
        }
        if (phase === "waiting") update("queued", 1);
      } else if (response.status !== 204) return;
    } catch {
      // The original request remains authoritative.
    } finally {
      clearTimeout(deadline);
    }
    if (!closed) timer = setTimeout(poll, 1500);
  }
  return () => { closed = true; clearTimeout(timer); current?.abort(); };
}

type Outcome = { blob: Blob } | { error: JobError } | { cancelled: true };

// Both the editor and the batch use the same upload progress, timeouts,
// cancellation and validation. No retry ever happens without a user action.
export function requestImage(file: File, mode: Mode, fields: Record<string,string>, signal: AbortSignal,
  update: (phase: Phase, progress: number) => void): Promise<Outcome> {
  return new Promise(resolve => {
    if (signal.aborted) return resolve({ cancelled: true });
    const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2,"0")).join("");
    const data = new FormData();
    data.append("file", file);
    for (const [key, value] of Object.entries(fields)) data.set(key, value);
    const xhr = new XMLHttpRequest();
    let stop: (() => void) | undefined;
    let finished = false;
    const started = performance.now();
    function finish(outcome: Outcome) {
      if (finished) return;
      finished = true;
      signal.removeEventListener("abort", abort);
      stop?.();
      resolve(outcome);
    }
    function abort() {
      finish({ cancelled: true });
      xhr.abort();
    }
    signal.addEventListener("abort", abort, { once: true });
    xhr.upload.onprogress = e => {
      if (!finished && e.lengthComputable && e.total > 0) update("uploading", e.loaded / e.total);
    };
    xhr.upload.onload = () => {
      if (finished) return;
      // XHR measures timeout from send(). Allow upload, the configured wait,
      // the 180s worker deadline and 30s for delivery separately.
      const wait = Number(document.getElementById("app")?.dataset.queueWait) || 90_000;
      xhr.timeout = Math.ceil(performance.now() - started) + wait + 210_000;
      update("submitted", 1);
      stop = watch(id, update);
    };
    xhr.onerror = () => finish({ error: { message: "offline" } });
    xhr.ontimeout = () => finish({ error: { message: "timeout" } });
    xhr.onabort = () => finish({ cancelled: true });
    xhr.onload = () => {
      if (xhr.status !== 200) {
        finish({ error: describe(xhr.status, xhr.getResponseHeader("Retry-After")) });
        return;
      }
      const blob: Blob = xhr.response;
      const type = mode === "removebg" ? "image/png" : "image/svg+xml";
      if (!blob?.size || blob.type.split(";")[0] !== type) finish({ error: { message: "interrupted" } });
      else finish({ blob });
    };
    try {
      xhr.open("POST", "/api/" + mode);
      xhr.responseType = "blob";
      xhr.timeout = 300_000;
      xhr.setRequestHeader("X-PixelForge-Job", id);
      xhr.send(data);
    } catch {
      finish({ error: { message: "offline" } });
    }
  });
}
