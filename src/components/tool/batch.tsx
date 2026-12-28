import { useEffect, useRef, useState } from "react";
// Once results are ready the ZIP must also work without a connection.
import { zipSync } from "fflate";
import { useCopy, type Copy } from "@/app/i18n";
import { Button } from "../ui";
import { IconDownload, IconUpload } from "../icons";
import { Studio } from "./studio";
import { checkEditor, requestImage, type Phase } from "./request";
import { useNow, type RunArgs } from "./use-job";
import { ACCEPT, batchFileName, formatBytes, looksLikeImage, MAX_UPLOAD_BYTES } from "./format";
import { summarize } from "./settings";

type Item = { file: File; status: "pending" | "working" | "cancelled" | "ready" | "failed";
  phase?: Phase; progress?: number; retryable?: boolean; error?: keyof Copy; data?: Blob; href?: string; name?: string };
const maxFiles = 12;
const maxBytes = 100 * 1024 * 1024;
function prepare(files: File[]): Item[] {
  return files.map(file => !looksLikeImage(file) || !file.size ? {file,status:"failed",error:"invalid"}
    : file.size > MAX_UPLOAD_BYTES ? {file,status:"failed",error:"tooBig"} : {file,status:"pending"});
}
const fits = (files: File[]) => files.length<=maxFiles && files.reduce((n,f)=>n+f.size,0)<=maxBytes;

export function Batch({ files, mode, fields, settings, close }: Omit<RunArgs,"file"> & { files: File[]; close: () => void }) {
  const { c, lang, text } = useCopy();
  const picker = useRef<HTMLInputElement>(null);
  const [items, setItems] = useState<Item[]>(()=>prepare(fits(files)?files:[]));
  const [message,setMessage] = useState<keyof Copy | null>(()=>fits(files)?null:"batchLimit");
  const [retryAt,setRetryAt] = useState(0);
  const now = useNow(retryAt > 0);
  const remaining = retryAt && now ? Math.max(0,Math.ceil((retryAt - now) / 1000)) : 0;
  const [running,setRunning] = useState(false);
  const [packing,setPacking] = useState(false);
  useEffect(()=>{
    if (!retryAt) return;
    const timer = setTimeout(()=>setRetryAt(0),Math.max(0,retryAt-Date.now()));
    return ()=>clearTimeout(timer);
  },[retryAt]);
  const skipped = useRef(new Set<number>());
  const current = useRef<{ i:number; ac:AbortController } | null>(null);
  const stopped = useRef(false);
  const urls = useRef(new Set<string>());
  const done=items.filter(x=>x.status==="ready");
  const resume=items.some(x=>x.status==="ready" || x.status==="failed" && x.retryable);
  const waiting=items.some(x=>x.status==="pending");
  const zipOK=done.reduce((n,x)=>n+(x.data?.size||0),0)<=maxBytes;
  useEffect(()=>{
    const registry=urls.current;
    return ()=>{
      stopped.current=true;
      current.current?.ac.abort();
      for(const url of registry) URL.revokeObjectURL(url);
      registry.clear();
    };
  },[]);
  function add(extra: File[]) {
    if (running || packing) return;
    if(!fits([...items.map(x=>x.file),...extra])) { setMessage("batchLimit"); return; }
    setMessage(null);
    setItems(old=>[...old,...prepare(extra)]);
  }
  function patch(i:number,part:Partial<Item>) {
    setItems(old=>old.map((x,j)=>j===i?{...x,...part}:x));
  }
  function remove(i: number) {
    const item = items[i];
    if (item.href) {
      URL.revokeObjectURL(item.href);
      urls.current.delete(item.href);
    }
    setMessage(null);
    setItems(old=>old.filter((_,j)=>j!==i));
  }
  function cancel(i:number) {
    skipped.current.add(i);
    if(current.current?.i===i) current.current.ac.abort();
    patch(i,{status:"cancelled"});
  }
  async function run(only?: number) {
    if (running || packing || current.current || !!retryAt || !zipOK) return;
    setRunning(true);
    setMessage(null);
    skipped.current.clear();
    stopped.current=false;
    const names=done.map(x=>x.name!);
    let recheckEditor=resume;
    let bytes=done.reduce((n,x)=>n+(x.data?.size||0),0);
    try {
      for (const [i,item] of items.entries()) {
        if (stopped.current || bytes>maxBytes) break;
        if (skipped.current.has(i)) continue;
        if (only === undefined ? item.status !== "pending"
          : i !== only || !(item.status === "failed" && item.retryable)) continue;

        const ac=new AbortController();
        current.current={i,ac};
        patch(i,{status:"working",phase:"uploading",progress:0,error:undefined,retryable:false});
        const refusal=recheckEditor ? await checkEditor(ac.signal) : null;
        const result=refusal ? {error:refusal} : await requestImage(item.file,mode,fields,ac.signal,(phase,progress)=>{
          if (current.current?.ac===ac && !ac.signal.aborted) patch(i,{phase,progress});
        });
        current.current=null;
        if (stopped.current || skipped.current.has(i) || "cancelled" in result) continue;
        recheckEditor=false;
        if ("error" in result) {
          const {message,status,retryAt}=result.error;
          const retryable=!status || status===401 || status===412 || status===429 || status>=500;
          patch(i,{status:"failed",error:message,retryable});
          if (retryAt) setRetryAt(retryAt);
          if (refusal || message==="offline" || status===401 || status===403 || status===412 || status===429 || status===503) break;
          continue;
        }

        const {blob}=result;
        const name=batchFileName(item.file.name,mode,i+1,names);
        names.push(name);
        const href=URL.createObjectURL(blob);
        urls.current.add(href);
        bytes+=blob.size;
        patch(i,{status:"ready",data:blob,name,href});
      }
    } finally {current.current=null;setRunning(false);}
  }
  function label(x:Item) {
    if (x.status !== "working" || !x.phase) return c[x.error??x.status];
    if (x.phase==="uploading") return c.uploading;
    return x.phase==="processing" ? c.working : c[x.phase];
  }
  async function download() {
    setPacking(true);
    try {
      const entries: Record<string, Uint8Array> = Object.create(null);
      for(const x of done) entries[x.name!]=new Uint8Array(await x.data!.arrayBuffer());
      const url=URL.createObjectURL(new Blob([zipSync(entries,{level:0})],{type:"application/zip"}));
      const a=document.createElement("a");
      setTimeout(()=>URL.revokeObjectURL(url),30000);
      a.download="PixelForge.zip";a.href=url;a.click();
      setMessage(previous=>previous==="zipFailed"?null:previous);
    } catch {setMessage("zipFailed");} finally {setPacking(false);}
  }
  return <Studio title={c.batch} close={close} locked={running||packing}>
    <div className="batch" onDrop={e=>{e.preventDefault();e.stopPropagation();add(Array.from(e.dataTransfer.files));}}>
      <div className="batch-heading">
        <div><strong>{c[mode]}</strong><small>{summarize(c,settings)}</small></div>
        <Button icon={<IconUpload/>} disabled={running||packing} onClick={()=>picker.current?.click()}>{c.addFiles}</Button>
      </div>
      <input hidden type="file" multiple ref={picker} accept={ACCEPT} onChange={e=>{add(Array.from(e.target.files||[]));e.target.value="";}}/>
      <p>{c.batchInfo}</p>
      <ol>
        {items.map((x,i)=><li key={i}>
          <b>{String(i+1).padStart(2,"0")}</b>
          <div><strong title={x.file.name}>{x.file.name}</strong>
            <small data-state={x.status} data-phase={x.status==="working" ? x.phase : undefined}>
              {formatBytes(x.file.size,lang)} · <span role="status">{label(x)}</span>
              {x.status==="working" && x.phase==="uploading" && <span aria-hidden> {Math.round((x.progress??0)*100)}%</span>}
            </small>
            {x.status==="failed" && x.retryable && <div className="batch-recovery">
              {x.error==="expired" && <a href="/api/auth/login" target="_blank" rel="noopener">{text("loginLabel")} ↗</a>}
              {x.error==="accountChanged" && <a href="/" target="_blank" rel="noopener">{c.openTab} ↗</a>}
              <Button variant="ghost" size="sm" disabled={running||packing||!!retryAt||!zipOK}
                aria-label={c.retry+" · "+x.file.name} onClick={()=>void run(i)}>{c.retry}</Button>
            </div>}
          </div>
          {x.href && !zipOK && <Button size="sm" variant="ghost" disabled={running||packing} onClick={()=>remove(i)}>{c.clear}</Button>}
          {x.href ? <a className="btn btn-secondary btn-sm" href={x.href} download={x.name} aria-label={c.download+" "+x.name}><IconDownload/></a>
            : x.status==="pending" || x.status==="working" ?
            <Button variant="ghost" size="sm" onClick={()=>cancel(i)}>{c.cancel}</Button> :
            <Button variant="ghost" size="sm" disabled={running||packing} onClick={()=>remove(i)}>{c.clear}</Button>}
        </li>)}
      </ol>
      {items.length>0 && <div className="batch-meter" aria-live="polite">
        <progress aria-label={c.complete} value={done.length} max={items.length}/><span>{done.length} / {items.length} · {c.complete}</span>
      </div>}
      {remaining>0 && <p className="batch-delay">{c.retryIn} {remaining} s</p>}
      {(!zipOK||message) && <p role="alert">{!zipOK?c.zipError:message&&c[message]}</p>}
    </div>
    <footer>
      {running ? <Button variant="danger" onClick={()=>{
        stopped.current=true;items.forEach((x,i)=>{if(x.status==="working"||x.status==="pending") cancel(i);});
      }}>{c.stopBatch}</Button> :
        waiting && <Button variant="primary" disabled={packing||!zipOK||!!retryAt} onClick={()=>void run()}>{resume?c.resumeBatch:c.startBatch}</Button>}
      {!!done.length && <Button variant={waiting?"secondary":"primary"} className="studio-primary" icon={<IconDownload/>}
        disabled={running||!zipOK} loading={packing} onClick={download}>{c.downloadZip}</Button>}
    </footer>
  </Studio>;
}
