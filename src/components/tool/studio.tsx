import { useEffect, useId, useRef, type ReactNode } from "react";
import { useCopy } from "@/app/i18n";
import { IconX } from "../icons";
import { Button } from "../ui";

export function Studio({ title, close, children, locked = false }: {
  title: string; close: () => void; children: ReactNode; locked?: boolean;
}) {
  const { c } = useCopy();
  const id = useId();
  const el = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const node = el.current!;
    node.showModal();
    return () => node.close();
  }, []);
  return <dialog className="studio" ref={el} aria-labelledby={id} onCancel={e => {
    e.preventDefault();
    if (!locked) close();
  }}>
    <header><h2 id={id}>{title}</h2>
      <Button size="sm" variant="ghost" disabled={locked} aria-label={c.dismiss} onClick={close}><IconX/></Button>
    </header>
    {children}
  </dialog>;
}

export function loadImage(url: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error("Unsupported image"));
    img.src = url;
  });
}

export function encode(canvas: HTMLCanvasElement, type = "image/png", quality = 0.92): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob(blob => {
      if (blob && blob.type === type) resolve(blob);
      else reject(new Error("Encoding failed"));
    }, type, quality);
  });
}
