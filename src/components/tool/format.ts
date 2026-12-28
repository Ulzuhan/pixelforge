/**
 * Lo que hace falta para hablar de ficheros e imágenes en la interfaz:
 * tamaños, tiempos, nombres de salida y las dimensiones de lo que se carga.
 */

import type { Mode } from "./settings";

export const MAX_UPLOAD_BYTES = 50 * 1024 * 1024;
export const ACCEPT = "image/png,image/jpeg,image/webp,image/bmp,image/tiff";

const MIMES = new Set(["image/png", "image/jpeg", "image/webp", "image/bmp", "image/tiff"]);
const EXTENSIONS = /\.(png|jpe?g|webp|bmp|tiff?)$/i;

export function looksLikeImage(file: File): boolean {
  return MIMES.has(file.type) || EXTENSIONS.test(file.name);
}

function decimal(value: number, digits: number, lang: string) {
  return value.toLocaleString(lang, { minimumFractionDigits: digits, maximumFractionDigits: digits });
}

export function formatBytes(bytes: number, lang: string): string {
  const units = lang === "fr" ? ["o", "Ko", "Mo"] : ["B", "KB", "MB"];
  const scale = bytes < 1024 ? 0 : bytes < 1024 ** 2 ? 1 : 2;
  const amount = bytes / 1024 ** scale;
  return decimal(amount, scale && amount < 10 ? scale : 0, lang) + " " + units[scale];
}

export function formatSeconds(ms: number, lang: string): string {
  const seconds = Math.round(ms / 1000);
  if (ms < 10000) return decimal(ms / 1000, 1, lang) + " s";
  if (seconds < 60) return seconds + " s";
  return Math.floor(seconds / 60) + " min " + seconds % 60 + " s";
}

export function formatDims(width: number, height: number, lang: string) {
  return width.toLocaleString(lang) + " × " + height.toLocaleString(lang);
}

export function baseName(name: string): string {
  return name.replace(/\.[^.]+$/, "") || "image";
}

export function batchFileName(file: string, mode: Mode, position: number, existing: readonly string[]) {
  const clean = baseName(file).normalize("NFC").replace(/[^\p{L}\p{N} _-]/gu, "_");
  const stem = Array.from(clean).slice(0, 48).join("");
  // Removing a row can reuse its neighbour's position. Reserve the entire
  // numeric prefix so even case-insensitive extractors keep both results.
  let number = position;
  while (existing.some(name => Number.parseInt(name, 10) === number)) number++;
  return String(number).padStart(2, "0") + "-" + stem + (mode === "removebg" ? "-nobg.png" : ".svg");
}

/** Las dimensiones de una imagen ya en el navegador, sin subirla a ningún sitio. */
export function imageDims(url: string): Promise<{ width: number; height: number }> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve({ width: img.naturalWidth, height: img.naturalHeight });
    img.onerror = () => reject(new Error("Could not decode that image"));
    img.src = url;
  });
}

/** Tamaño y número de trazos de un SVG, leídos del texto. */
export function svgInfo(text: string): { width?: number; height?: number; paths: number } {
  const paths = (text.match(/<path\b/g) ?? []).length;
  const head = text.slice(0, 2000);
  const viewBox = head.match(/viewBox="\s*[\d.-]+[\s,]+[\d.-]+[\s,]+([\d.]+)[\s,]+([\d.]+)\s*"/);
  if (viewBox) return { width: Math.round(Number(viewBox[1])), height: Math.round(Number(viewBox[2])), paths };
  const w = head.match(/\swidth="([\d.]+)(px)?"/);
  const h = head.match(/\sheight="([\d.]+)(px)?"/);
  if (w && h) return { width: Math.round(Number(w[1])), height: Math.round(Number(h[1])), paths };
  return { paths };
}
