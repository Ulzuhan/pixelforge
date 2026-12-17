import { useEffect, useRef, useState } from "react";
import { useCopy, type Copy } from "@/app/i18n";
import { Button } from "../ui";
import { IconDownload, IconUpload } from "../icons";
import { Studio } from "./studio";
import { describe, type RunArgs } from "./use-job";
import { ACCEPT, baseName, formatBytes, looksLikeImage, MAX_UPLOAD_BYTES } from "./format";
import { summarize } from "./settings";

type Item = { file: File; status: "pending" | "working" | "cancelled" | "ready" | "failed";
  error?: keyof Copy; data?: Blob; href?: string; name?: string };
const maxFiles = 12;
const maxBytes = 100 * 1024 * 1024;
function prepare(files: File[]): Item[] {
  return files.map(file => !looksLikeImage(file) || !file.size ? {file,status:"failed",error:"invalid"}
    : file.size > MAX_UPLOAD_BYTES ? {file,status:"failed",error:"tooBig"} : {file,status:"pending"});
}
const fits = (files: File[]) => files.length<=maxFiles && files.reduce((n,f)=>n+f.size,0)<=maxBytes;

export function Batch({ files, mode, fields, settings, close }: Omit<RunArgs,"file"> & { files: File[]; close: () => void }) {
  const { c, lang } = useCopy();
  const picker = useRef<HTMLInputElement>(null);
  const [items, setItems] = useState<Item[]>(()=>prepare(fits(files)?files:[]));
  const [message,setMessage] = useState<keyof Copy | null>(()=>fits(files)?null:"batchLimit");
  const [running,setRunning] = useState(false);
  const [packing,setPacking] = useState(false);
  const skipped = useRef(new Set<number>());
  const current = useRef<{ i:number; ac:AbortController } | null>(null);
  const stopped = useRef(false);
  const urls = useRef(new Set<string>());
  const names = useRef(new Set<string>());
  const done=items.filter(x=>x.status==="ready");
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
    if (item.name) names.current.delete(item.name);
    setMessage(null);
    setItems(old=>old.filter((_,j)=>j!==i));
  }
  function cancel(i:number) {
    skipped.current.add(i);
    if(current.current?.i===i) current.current.ac.abort();
    patch(i,{status:"cancelled"});
  }
  async function run() {
    if (running || current.current || !waiting) return;
    setRunning(true);
    setMessage(null);
    skipped.current.clear();
    stopped.current=false;
    let bytes=done.reduce((n,x)=>n+(x.data?.size||0),0);
    try {
      for(const [i,item] of items.entries()) {
        if(stopped.current || bytes>maxBytes) break;
        if(item.status!=="pending" || skipped.current.has(i)) continue;
        const ac=new AbortController();
        current.current={i,ac};
        const timer=setTimeout(()=>ac.abort(),190000);
        patch(i,{status:"working"});
        try {
          const data=new FormData();
          data.append("file",item.file);
          for(const [key,value] of Object.entries(fields)) data.set(key,value);
          const response=await fetch("/api/"+mode,{method:"POST",body:data,signal:ac.signal,redirect:"error"});
          if(!response.ok) {
            const error=describe(response.status,response.headers.get("Retry-After"));
            patch(i,{status:"failed",error:error.message});
            if([401,403,429,503].includes(response.status)) { setMessage(error.message); break; }
            continue;
          }
          const blob=await response.blob();
          if(ac.signal.aborted) throw new Error();
          const png=mode==="removebg";
          if(blob.type.split(";")[0]!==(png?"image/png":"image/svg+xml") || !blob.size) {
            patch(i,{status:"failed",error:"unreadable"}); continue;
          }
          // Numbering also disambiguates duplicate filenames in a ZIP.
          const stem=Array.from(baseName(item.file.name).replace(/[^\p{L}\p{N} _-]/gu,"_")).slice(0,48).join("");
          let number=i+1;
          const suffix="-"+stem+(png?"-nobg.png":".svg");
          while(names.current.has(String(number).padStart(2,"0")+suffix)) number++;
          const name=String(number).padStart(2,"0")+suffix;
          names.current.add(name);
          const href=URL.createObjectURL(blob);
          urls.current.add(href);
          bytes+=blob.size;
          patch(i,{status:"ready",data:blob,name,href});
        } catch {
          if(!skipped.current.has(i) && !stopped.current) {
            patch(i,{status:"failed",error:ac.signal.aborted?"timeout":"offline"});
            if(!ac.signal.aborted) {setMessage("offline");break;}
          }
        } finally {clearTimeout(timer);current.current=null;}
      }
    } finally {setRunning(false);}
  }
  async function download() {
    setPacking(true);
    try {
      const {zipSync}=await import("fflate");
      const entries: Record<string, Uint8Array> = Object.create(null);
      for(const x of done) entries[x.name!]=new Uint8Array(await x.data!.arrayBuffer());
      const url=URL.createObjectURL(new Blob([new Uint8Array(zipSync(entries,{level:0}))],{type:"application/zip"}));
      const a=document.createElement("a");
      a.download="PixelForge.zip";a.href=url;a.click();
      setTimeout(()=>URL.revokeObjectURL(url),30000);
    } catch {setMessage("zipError");} finally {setPacking(false);}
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
            <small data-state={x.status}>{formatBytes(x.file.size,lang)} · {c[x.error??x.status]}</small></div>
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
      {(!zipOK||message) && <p role="alert">{!zipOK?c.zipError:message&&c[message]}</p>}
    </div>
    <footer>
      {running ? <Button variant="danger" onClick={()=>{
        stopped.current=true;items.forEach((x,i)=>{if(x.status==="working"||x.status==="pending") cancel(i);});
      }}>{c.stopBatch}</Button> :
        waiting && <Button variant="primary" disabled={packing||!zipOK} onClick={run}>{c.startBatch}</Button>}
      {!!done.length && <Button variant={waiting?"secondary":"primary"} className="studio-primary" icon={<IconDownload/>}
        disabled={running||!zipOK} loading={packing} onClick={download}>{c.download} ZIP</Button>}
    </footer>
  </Studio>;
}
