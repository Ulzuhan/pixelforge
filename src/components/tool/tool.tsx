import { useCopy, type Copy } from "@/app/i18n";
import sample from "@/images/headphones.webp";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Kbd, Segmented } from "../ui";
import { IconAlert, IconBezier, IconScissors, IconShield, IconSliders, IconUpload } from "../icons";
import { Canvas, type Backdrop, type LoadedImage, type View } from "./canvas";
import { Brush } from "./brush";
import { ExportImage } from "./export";
import { Batch } from "./batch";
import "./studio.css";
import { Dropzone } from "./dropzone";
import { ResultCard } from "./result";
import {
  DEFAULT_REMOVEBG,
  DEFAULT_VECTORIZE,
  RemoveBgPanel,
  VectorizePanel,
  toFormFields,
  type Mode,
  type RemoveBgSettings,
  type VectorizeSettings,
} from "./settings";
import { useJob, useNow } from "./use-job";
import { ACCEPT, MAX_UPLOAD_BYTES, formatSeconds, imageDims, looksLikeImage } from "./format";

export function Tool({ limitedModels }: { limitedModels: boolean }) {
  const { c, lang, text } = useCopy();
  const [mode, setMode] = useState<Mode>("removebg");
  const [bg, setBg] = useState<RemoveBgSettings>(DEFAULT_REMOVEBG);
  const [vec, setVec] = useState<VectorizeSettings>(DEFAULT_VECTORIZE);
  const [input, setInput] = useState<LoadedImage | null>(null);
  const [view, setView] = useState<View>("compare");
  const [backdrop, setBackdrop] = useState<Backdrop>({ kind: "checker", color: "#ff9a3c" });
  const [studio, setStudio] = useState<"brush" | "export" | File[] | null>(null);
  const close = () => setStudio(null);
  const [dragging, setDragging] = useState(false);
  const [toast, setToast] = useState<keyof Copy | null>(null);
  const toastTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  const { status, progress, startedAt, result, error, busy, isRunning, run, cancel, clear, refine } = useJob();
  const now = useNow(busy || Boolean(error?.retryAt));
  const retryIn = error?.retryAt ? Math.max(0, Math.ceil((error.retryAt - now) / 1000)) : 0;
  const workspace = useRef<HTMLDivElement>(null);
  const locked = busy || retryIn > 0 || Boolean(error?.signIn);

  const notify = useCallback((text: keyof Copy) => {
    setToast(text);
    if (toastTimer.current) clearTimeout(toastTimer.current);
    toastTimer.current = setTimeout(() => setToast(null), 3000);
  }, []);

  const inputUrl = input?.url ?? null;

  const latest = useRef(0);
  const loadFile = useCallback(
    async (file: File, nextMode?: Mode) => {
      if (isRunning()) {
        notify("jobInProgress");
        return;
      }
      if (!looksLikeImage(file)) {
        notify("invalid");
        return;
      }
      if (file.size > MAX_UPLOAD_BYTES) {
        notify("tooBig");
        return;
      }
      const id = ++latest.current;
      const url = URL.createObjectURL(file);
      let loaded: LoadedImage;
      try {
        loaded = { file, url, previewable: true, ...(await imageDims(url)) };
      } catch {
        // El navegador no la sabe dibujar (un TIFF en Chrome, por ejemplo); el
        // servidor sí, así que se acepta sin vista previa.
        loaded = { file, url, previewable: false };
      }
      if (latest.current !== id) { URL.revokeObjectURL(url); return; }
      if (inputUrl) URL.revokeObjectURL(inputUrl);
      clear();
      setView("compare");
      if (nextMode) setMode(nextMode);
      setInput(loaded);
    },
    [inputUrl, clear, notify, isRunning]
  );

  const chooseFiles = useCallback((files: File[]) => {
    if (isRunning()) return notify("jobInProgress");
    if (files.length > 1) {
      latest.current++;
      setStudio(files);
    } else if (files[0]) void loadFile(files[0]);
  }, [isRunning, loadFile, notify]);

  const runJob = useCallback(() => {
    if (!input || locked || isRunning()) return;
    // A different file may still be decoding when the user starts this job.
    latest.current++;
    setToast(null);
    setDragging(false);
    workspace.current?.scrollIntoView({ block: "nearest" });
    setView("compare");
    run({
      file: input.file,
      mode,
      fields: toFormFields(mode, bg, vec),
      settings: mode === "removebg" ? bg : vec,
    });
  }, [input, locked, isRunning, run, mode, bg, vec]);

  const switchMode = useCallback(
    (next: Mode) => {
      if (next === mode || isRunning()) return;
      clear();
      setView("compare");
      setMode(next);
    },
    [mode, clear, isRunning]
  );

  const clearAll = useCallback(() => {
    if (isRunning()) return;
    latest.current++;
    clear();
    if (inputUrl) URL.revokeObjectURL(inputUrl);
    setInput(null);
    if (fileInput.current) fileInput.current.value = "";
  }, [clear, inputUrl, isRunning]);

  const openPicker = useCallback(() => fileInput.current?.click(), []);

  const copyResult = useCallback(async () => {
    if (!result) return;
    try {
      if (result.kind === "svg") {
        await navigator.clipboard.writeText(await result.blob.text());
        notify("copiedSvg");
      } else {
        await navigator.clipboard.write([new ClipboardItem({ "image/png": result.blob })]);
        notify("copied");
      }
    } catch {
      notify("copyFail");
    }
  }, [result, notify]);

  // Arrastrar a cualquier punto de la página, pegar, y los atajos.
  useEffect(() => {
    let depth = 0;
    const hasFiles = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes("Files");
    const enter = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      if (studio) return;
      if (isRunning()) { notify("jobInProgress"); return; }
      depth++;
      setDragging(true);
    };
    const over = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault();
    };
    const leave = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setDragging(false);
    };
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth = 0;
      setDragging(false);
      if (!studio) chooseFiles(Array.from(e.dataTransfer?.files ?? []));
    };
    const paste = (e: ClipboardEvent) => {
      if (studio) return;
      const file = Array.from(e.clipboardData?.files ?? []).find(looksLikeImage);
      if (!file) return;
      e.preventDefault();
      void loadFile(file);
    };
    const key = (e: KeyboardEvent) => {
      if (studio) return;
      if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
        e.preventDefault();
        runJob();
      } else if (e.key === "Escape" && busy) {
        cancel();
      }
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragover", over);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drop);
    window.addEventListener("paste", paste);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragover", over);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", drop);
      window.removeEventListener("paste", paste);
      window.removeEventListener("keydown", key);
    };
  }, [studio, chooseFiles, loadFile, runJob, cancel, busy, isRunning, notify]);

  const stale = Boolean(result && JSON.stringify(result.settings) !== JSON.stringify(mode === "removebg" ? bg : vec));
  const elapsedMs = busy && startedAt ? Math.max(0, now - startedAt) : 0;

  async function openSample() {
    const id = ++latest.current;
    try {
      const res = await fetch(sample);
      if (!res.ok) throw new Error();
      const blob = await res.blob();
      if (latest.current === id) await loadFile(new File([blob], "Studio.webp", { type: "image/webp" }));
    } catch { notify("sampleFail"); }
  }

  const action = busy ? status === "uploading" ? c.uploading : status === "queued" ? c.queued : status === "submitted" ? c.submitted : c.working
    : result ? stale ? c.update : c.again : c[mode];
  const hint = !input ? c.startHint : busy ? formatSeconds(elapsedMs, lang) + " · Esc"
    : stale ? c.stale : null;
  const icon = mode === "removebg" ? <IconScissors /> : <IconBezier />;
  const runButton = <Button variant="primary" size="lg" className="w-full" disabled={!input || locked}
    loading={busy} onClick={runJob} icon={icon}>{action}</Button>;

  return <main className="wrap editor">
    {dragging && !busy && <div className="drop-overlay" aria-hidden><div>
      <IconUpload size={38} className="mx-auto text-accent"/><strong>{c.drop}</strong><p>{c.formats}</p>
    </div></div>}
    <div className="editor-head">
      <h1>{c.editor}</h1>
      <Button size="sm" className="batch-launch" disabled={busy} onClick={() => {latest.current++;setStudio([]);}}>
        <svg aria-hidden="true" width="17" height="17" fill="none" stroke="currentColor" strokeWidth="1.8" viewBox="0 0 24 24"><rect x="7" y="3" width="14" height="14" rx="3"/><path d="M3 8v10a3 3 0 0 0 3 3h10"/></svg>
        {c.batch}
      </Button>
      <Segmented size="lg" disabled={busy} label={c.mode} value={mode} onChange={switchMode} options={[
        { value: "removebg", label: c.removebg, icon: <IconScissors /> },
        { value: "vectorize", label: c.vectorize, icon: <IconBezier /> },
      ]} />
    </div>
    <div className="workspace">
      <div className="workspace-left" ref={workspace}>
        {input ? (
          <Canvas input={input} result={result} status={status} progress={progress} elapsedMs={elapsedMs}
            mode={mode} view={view} onView={setView} backdrop={backdrop} onBackdrop={setBackdrop}
            onReplace={openPicker} onClear={clearAll} onCancel={cancel} />
        ) : <Dropzone onOpen={openPicker} onSample={openSample} active={dragging}/>}
        {input && !busy && <div className="studio-tools">
          {result?.kind === "png" && input.previewable && <Button size="sm" onClick={()=>{latest.current++; setStudio("brush");}}>
            <svg aria-hidden="true" width="17" height="17" stroke="currentColor" strokeWidth="1.8" fill="none" viewBox="0 0 24 24"><path d="M8 14 18 3q3-2 3 2L11 17M8 14c-6-1-2 4-6 7 5 1 10 0 9-4Z"/></svg>
            {c.refine}
          </Button>}
          {((!result && input.previewable) || result?.kind === "png") && <Button size="sm" onClick={()=>{latest.current++; setStudio("export");}}>{c.exportAs}</Button>}
          {result?.kind === "png" && <Button size="sm" icon={<IconBezier/>} onClick={()=>{
            void loadFile(new File([result.blob], result.filename, {type:"image/png"}), "vectorize");
          }}>{c.traceCutout}</Button>}
        </div>}
        <div className="workspace-note">
          <span><IconShield size={17}/>{busy || result ? c.tempDesc : c.localHint}</span>
          {!busy && <span><Kbd>⌘ / Ctrl</Kbd> <Kbd>↵</Kbd> {c.run}</span>}
        </div>
      </div>
      <aside className="rail" aria-label={c.settings}>
        {result && <ResultCard result={result} onCopy={copyResult} onClear={clear} stale={stale} />}
        {error && <section role="alert" className="panel alert">
          <h2><IconAlert/>{c.failed}</h2>
          <p>{c[error.message]}</p>
          <div className="flex gap-2 flex-wrap">
            {error.signIn ? <a href="/api/auth/login" className="btn btn-primary btn-sm">{text("loginLabel")}</a> :
              <Button size="sm" variant="primary" disabled={retryIn>0 || !input} onClick={runJob}>
                {retryIn>0 ? c.retryIn + " " + retryIn + " s" : c.retry}
              </Button>}
            <Button size="sm" variant="ghost" onClick={clear}>{c.dismiss}</Button>
          </div>
        </section>}
        <section className="panel preferences">
          <h2><IconSliders />{c.settings}<span>{mode === "removebg" ? "PNG" : "SVG"}</span></h2>
          {mode === "removebg" ? <RemoveBgPanel limitedModels={limitedModels} value={bg} onChange={setBg}/> : <VectorizePanel value={vec} onChange={setVec}/>}
          <div className="run">
            {runButton}
            {hint && <p aria-live="polite">{hint}</p>}
          </div>
        </section>
      </aside>
    </div>
    {input && !error && <div className="mobile-action">
      {busy ? <Button className="w-full" onClick={cancel}>{c.cancel}</Button> : result && !stale ?
        <a href={result.url} download={result.filename} className="btn btn-primary btn-lg w-full">
          {c.download} {result.kind.toUpperCase()}
        </a> : runButton}
    </div>}
    {studio === "brush" && input && result && <Brush source={input.url} cutout={result.url}
      close={close} apply={blob=>{refine(blob);setView("after");close();}}/>}
    {studio === "export" && input && <ExportImage url={result?.url ?? input.url}
      name={result?.filename ?? input.file.name} width={result?.width ?? input.width ?? 1}
      height={result?.height ?? input.height ?? 1} backdrop={backdrop} close={close}/>}
    {Array.isArray(studio) && <Batch files={studio} mode={mode} settings={mode === "removebg" ? bg : vec}
      fields={toFormFields(mode,bg,vec)} close={close}/>}
    <input multiple ref={fileInput} type="file" accept={ACCEPT} disabled={busy} className="hidden"
      onChange={e => {
        chooseFiles(Array.from(e.target.files ?? []));
        e.target.value = "";
      }} />
    {toast && (toast !== "jobInProgress" || busy) && <div className="toast" role="status">{c[toast]}</div>}
  </main>;
}
