import { useEffect, useState } from "react";
import { useCopy } from "@/app/i18n";
import { Segmented } from "../ui";
import { IconDownload } from "../icons";
import { baseName, formatBytes, formatDims } from "./format";
import { Studio, loadImage, encode } from "./studio";
import type { Backdrop } from "./canvas";

type Format = "png" | "jpeg" | "webp";
type Preview = { key: string; url?: string; bytes?: number };
const maxSide = 8192;
const maxPixels = 16777216;

function supportsWebP() {
  const el = document.createElement("canvas");
  el.width = el.height = 1;
  return el.toDataURL("image/webp").startsWith("data:image/webp");
}

export function ExportImage({ url, name, width: w, height: h, backdrop, close }: {
  url: string; name: string; width: number; height: number; backdrop: Backdrop; close: () => void;
}) {
  const { c, lang } = useCopy();
  const [webp] = useState(supportsWebP);
  const [format, setFormat] = useState<Format>("png");
  const lossless = format === "webp" && !webp;
  const [quality, setQuality] = useState(90);
  const [margin, setMargin] = useState(0);
  const [color, setColor] = useState(backdrop.kind === "custom" ? backdrop.color : backdrop.kind === "black" ? "#000000" : "#ffffff");
  const [alpha, setAlpha] = useState(backdrop.kind.startsWith("checker"));
  const transparent = alpha && format !== "jpeg";
  const scale = Math.min(1, maxSide / Math.max(w,h), Math.sqrt(maxPixels/(w*h)));
  const [width,setWidth] = useState(Math.max(1, Math.floor(w*scale)));
  const [height,setHeight] = useState(Math.max(1, Math.floor(h*scale)));
  const [lock,setLock] = useState(true);
  const [preview,setPreview] = useState<Preview>();
  const valid = Number.isInteger(width) && Number.isInteger(height) && width > 0 && height > 0 &&
    width <= maxSide && height <= maxSide && width*height <= maxPixels;
  const key = JSON.stringify([format, width, height, quality, margin, transparent, color, url]);
  const current = preview?.key === key && valid ? preview : undefined;
  useEffect(() => {
    if (!valid) return;
    let cancelled = false, href = "";
    const timer = setTimeout(async () => {
      try {
        const img = await loadImage(url);
        if (cancelled) return;
        const el = document.createElement("canvas");
        el.width = width;
        el.height = height;
        const ctx = el.getContext("2d")!;
        if (!transparent) {
          ctx.fillStyle = color;
          ctx.fillRect(0, 0, width, height);
        }
        ctx.imageSmoothingQuality = "high";
        const ratio = Math.min(width/img.naturalWidth, height/img.naturalHeight) * (1 - 2*margin/100);
        const dx = img.naturalWidth * ratio, dy = img.naturalHeight * ratio;
        ctx.drawImage(img, (width-dx)/2, (height-dy)/2, dx, dy);
        let blob: Blob;
        if (lossless) {
          // WebKit can decode WebP but may silently return PNG from toBlob.
          const codec = await import("@stacksjs/ts-webp");
          if (cancelled) return;
          const rgba = ctx.getImageData(0, 0, width, height);
          const data = new Uint8Array(rgba.data.buffer);
          const bytes = codec.encode({data, width, height, hasAlpha:transparent}, {lossless:true});
          blob = new Blob([new Uint8Array(bytes)], {type:"image/webp"});
        } else {
          blob = await encode(el, "image/"+format, quality/100);
        }
        el.width = el.height = 0;
        if (cancelled) return;
        href = URL.createObjectURL(blob);
        setPreview({ key, url:href, bytes:blob.size });
      } catch { if (!cancelled) setPreview({key}); }
    }, 175);
    return () => { cancelled=true; clearTimeout(timer); if(href) URL.revokeObjectURL(href); };
  }, [key, url, valid, lossless, color, format, width, height, transparent, quality, margin]);
  function resize(x:number,y:number) {setWidth(x);setHeight(y);}
  return <Studio title={c.exportAs} close={close}>
    <div className="export-grid">
      <div className="export-preview">
        {current?.url ? <img className="checker" alt={c.result} src={current.url}/> :
          <p role="status">{!valid ? c.exportLimit : current ? c.imageError : c.working}</p>}
      </div>
      <div className="export-controls">
        <Segmented label={c.fileType} value={format} onChange={setFormat}
          options={[{value:"png",label:"PNG"}, {value:"jpeg",label:"JPEG"}, {value:"webp",label:"WebP"}]}/>
        {lossless && <small>{c.lossless}</small>}
        {format !== "png" && !lossless && <label>{c.quality} · {quality}%
          <input type="range" min="10" max="100" value={quality} onChange={e=>setQuality(+e.target.value)}/></label>}
        <div className="size-grid">
          <label>{c.width}<input type="number" min="1" max={maxSide} value={width || ""} onChange={e=>{
            const n=+e.target.value; resize(n, lock ? Math.max(1,Math.round(n*h/w)) : height);
          }}/></label>
          <label>{c.height}<input type="number" min="1" max={maxSide} value={height || ""} onChange={e=>{
            const n=+e.target.value; resize(lock ? Math.max(1,Math.round(n*w/h)) : width,n);
          }}/></label>
        </div>
        <label><input type="checkbox" checked={lock} onChange={e=>{
          setLock(e.target.checked);
          if(e.target.checked) resize(width,Math.max(1,Math.round(width*h/w)));
        }}/> {c.ratio}</label>
        <label>{c.margin} · {margin}%
          <input type="range" min="0" max="40" value={margin} onChange={e=>setMargin(+e.target.value)}/></label>
        {format!=="jpeg" && <label><input type="checkbox" checked={transparent} onChange={e=>setAlpha(e.target.checked)}/> {c.transparent}</label>}
        {!transparent && <label className="color-line">{c.bgColor} <input type="color" value={color} onChange={e=>setColor(e.target.value)}/>{color}</label>}
        <small>{c.localExport}</small>
      </div>
    </div>
    <footer>
      <strong aria-live="polite">{current?.bytes ? formatDims(width,height,lang)+" px · "+formatBytes(current.bytes,lang) : ""}</strong>
      {current?.url && <a href={current.url} download={baseName(name)+"."+format} className="btn btn-primary studio-primary">
        <IconDownload/>{c.download} {format.toUpperCase()}
      </a>}
    </footer>
  </Studio>;
}
