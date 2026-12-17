import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent } from "react";
import { useCopy } from "@/app/i18n";
import { Button, Segmented } from "../ui";
import { Studio, loadImage, encode } from "./studio";

type Point = [number, number];
type Stroke = { restore: boolean; radius: number; points: Point[] };
type Layers = { original: HTMLImageElement; initial: HTMLImageElement; ctx: CanvasRenderingContext2D };

function paint({ ctx, original }: Layers, s: Stroke, a: Point, b: Point) {
  const r = s.radius;
  const angle = Math.atan2(b[1] - a[1], b[0] - a[0]);
  ctx.save();
  ctx.beginPath();
  ctx.arc(...a, r, angle + Math.PI / 2, angle + Math.PI * 1.5);
  ctx.arc(...b, r, angle - Math.PI / 2, angle + Math.PI / 2);
  ctx.closePath();
  ctx.clip();
  const { width, height } = ctx.canvas;
  ctx.clearRect(0, 0, width, height);
  if (s.restore) ctx.drawImage(original, 0, 0, width, height);
  ctx.restore();
}

// History contains brush coordinates instead of full-resolution canvas copies.
export function Brush({ source, cutout, close, apply }: {
  source: string; cutout: string; close: () => void; apply: (blob: Blob) => void;
}) {
  const { c } = useCopy();
  const canvas = useRef<HTMLCanvasElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const ring = useRef<HTMLSpanElement>(null);
  const layers = useRef<Layers | null>(null);
  const strokes = useRef<Stroke[]>([]);
  const active = useRef<{ id: number; stroke: Stroke } | null>(null);
  const [index, setIndex] = useState(0);
  const [count, setCount] = useState(0);
  const [mode, setMode] = useState<"erase" | "restore" | "pan">("erase");
  const drag = useRef<{ id:number; x:number; y:number } | null>(null);
  const [zoom, setZoom] = useState(1);
  const prevZoom = useRef(1);
  useLayoutEffect(() => {
    const node = box.current!;
    const ratio = zoom / prevZoom.current;
    node.scrollLeft = (node.scrollLeft + node.clientWidth/2)*ratio - node.clientWidth/2;
    node.scrollTop = (node.scrollTop + node.clientHeight/2)*ratio - node.clientHeight/2;
    prevZoom.current = zoom;
  }, [zoom]);
  const [size, setSize] = useState(38);
  const [fit, setFit] = useState(0);
  const [failed, setFailed] = useState(false);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    let cancelled = false;
    const el = canvas.current!, wrap = box.current!;
    const observer = new ResizeObserver(() => {
      setFit(Math.min(wrap.clientWidth / el.width, wrap.clientHeight / el.height) * el.width);
    });
    Promise.all([loadImage(source), loadImage(cutout)]).then(([original, initial]) => {
      if (cancelled) return;
      el.width = initial.naturalWidth;
      el.height = initial.naturalHeight;
      const ctx = el.getContext("2d");
      if (!ctx) throw new Error();
      ctx.drawImage(initial, 0, 0);
      layers.current = { original, initial, ctx };
      observer.observe(wrap);
    }).catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; observer.disconnect(); layers.current = null; };
  }, [source, cutout]);

  function replay(to: number) {
    const l = layers.current;
    if (!l || active.current || to < 0 || to > count) return;
    const { ctx, initial } = l;
    ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height);
    ctx.drawImage(initial, 0, 0);
    for (const s of strokes.current.slice(0, to)) {
      s.points.forEach((b, i, list) => paint(l, s, list[i - 1] ?? b, b));
    }
    setIndex(to);
  }
  function draw(e: PointerEvent<HTMLCanvasElement>) {
    const l = layers.current, el = e.currentTarget;
    if (!l || !e.isPrimary || saving) return;
    if (mode === "pan") {
      const node = box.current!;
      if (e.type === "pointerdown") {
        el.setPointerCapture(e.pointerId);
        drag.current = {id:e.pointerId, x:e.clientX+node.scrollLeft, y:e.clientY+node.scrollTop};
      }
      if (drag.current?.id === e.pointerId) {
        node.scrollLeft = drag.current.x-e.clientX;
        node.scrollTop = drag.current.y-e.clientY;
      }
      return;
    }
    const b = el.getBoundingClientRect(), scale = el.width / b.width;
    const x = e.clientX - b.left, y = e.clientY - b.top;
    const pt: Point = [x * scale, y * scale];
    Object.assign(ring.current!.style, { display: "block", left: x+"px", top: y+"px", width: size+"px", height: size+"px" });
    if (e.type === "pointerdown" && e.button === 0) {
      el.setPointerCapture(e.pointerId);
      const stroke = { restore: mode === "restore", radius: size * scale / 2, points: [] as Point[] };
      strokes.current.splice(index, Infinity, stroke);
      active.current = { id: e.pointerId, stroke };
      setCount(index + 1);
      setIndex(index + 1);
    }
    const current = active.current;
    if (current?.id !== e.pointerId) return;
    const s = current.stroke;
    paint(l, s, s.points.at(-1) ?? pt, pt);
    s.points.push(pt);
  }
  async function save() {
    setSaving(true);
    try { apply(await encode(canvas.current!)); }
    catch { setFailed(true); setSaving(false); }
  }
  return <Studio title={c.refine} close={close} locked={saving}>
    <div className="brush-tools">
      <Segmented label={c.brush} value={mode} onChange={setMode} options={[
        {value:"erase", label:c.erase}, {value:"restore", label:c.restore}, {value:"pan", label:c.pan}
      ]}/>
      <label>{c.brush} <input type="range" min="3" max="140" value={size} onChange={e=>setSize(+e.target.value)}/> {size} px</label>
      <label>{c.zoom} <input type="range" min="1" max="6" step=".5" value={zoom} onChange={e=>setZoom(+e.target.value)}/> {zoom}×</label>
    </div>
    <div className="brush-box" ref={box}>
      <div className="brush-layer checker" style={{ width:fit * zoom }}>
        <canvas ref={canvas} data-pan={mode==="pan"} aria-label={c.refine} onPointerDown={draw} onPointerMove={draw}
          onLostPointerCapture={()=>{active.current=null; drag.current=null;}}
          onPointerLeave={()=>{ring.current!.style.display="none";}}/>
        <span ref={ring}/>
      </div>
    </div>
    {failed && <p role="alert">{c.imageError}</p>}
    <footer>
      <Button size="sm" disabled={!index || saving} onClick={()=>replay(index-1)}>↶ {c.undo}</Button>
      <Button size="sm" disabled={index === count || saving} onClick={()=>replay(index+1)}>↷ {c.redo}</Button>
      <Button className="studio-primary" variant="primary" disabled={!index} loading={saving} onClick={save}>{c.applyMask}</Button>
    </footer>
  </Studio>;
}
