import { useCopy, type Copy } from "@/app/i18n";
import { useState } from "react";
import { Button, Choice, Disclosure, Segmented, Slider, Switch } from "../ui";
import { IconRefresh } from "../icons";

export type Mode = "removebg" | "vectorize";

/* ── Quitar fondo ──────────────────────────────────────────────────────── */
export const MODELS = [
  { id: "u2net", name: "U²-Net", blurb: "u2net", tag: "balanced", tone: "accent" },
  { id: "isnet-general-use", name: "ISNet", blurb: "isnet", tag: "precise", tone: undefined },
  { id: "silueta", name: "Silueta", blurb: "silueta", tag: "fast", tone: undefined },
  { id: "u2netp", name: "U²-Net Lite", blurb: "u2netp", tag: "fastest", tone: "ok" },
] as const;
export type ModelId = (typeof MODELS)[number]["id"];

export interface RemoveBgSettings {
  model: ModelId;
  alphaMatting: boolean;
  postProcess: boolean;
}

export const DEFAULT_REMOVEBG: RemoveBgSettings = { model: "u2net", alphaMatting: true, postProcess: true };

/* ── Vectorizar ────────────────────────────────────────────────────────── */
export interface VectorizeSettings {
  colormode: "color" | "binary";
  hierarchical: "stacked" | "cutout";
  curveMode: "spline" | "polygon" | "pixel";
  filterSpeckle: number;
  colorPrecision: number;
  layerDifference: number;
  cornerThreshold: number;
  lengthThreshold: number;
  spliceThreshold: number;
  pathPrecision: number;
}

export const DEFAULT_VECTORIZE: VectorizeSettings = {
  colormode: "color",
  hierarchical: "stacked",
  curveMode: "spline",
  filterSpeckle: 4,
  colorPrecision: 6,
  layerDifference: 16,
  cornerThreshold: 60,
  lengthThreshold: 4,
  spliceThreshold: 45,
  pathPrecision: 8,
};

type PresetValues = Pick<VectorizeSettings, "hierarchical" | "curveMode" | "colorPrecision" | "filterSpeckle" | "cornerThreshold" | "spliceThreshold">;

export const VEC_PRESETS: Array<{ id: "smooth" | "sharp" | "poster"; values: PresetValues }> = [
  {
    id: "smooth",
    values: { hierarchical: "stacked", curveMode: "spline", colorPrecision: 6, filterSpeckle: 4, cornerThreshold: 60, spliceThreshold: 45 },
  },
  {
    id: "sharp",
    values: { hierarchical: "cutout", curveMode: "polygon", colorPrecision: 8, filterSpeckle: 2, cornerThreshold: 90, spliceThreshold: 60 },
  },
  {
    id: "poster",
    values: { hierarchical: "stacked", curveMode: "spline", colorPrecision: 4, filterSpeckle: 10, cornerThreshold: 60, spliceThreshold: 45 },
  },
];

/** El preset que coincide con estos ajustes, o `null` si son a medida. */
export function presetOf(s: VectorizeSettings) {
  const match = VEC_PRESETS.find((p) => (Object.keys(p.values) as Array<keyof PresetValues>).every((k) => p.values[k] === s[k]));
  return match?.id ?? null;
}

const VEC_SLIDERS = [
  ["colorPrecision", 1, 12, ""], ["filterSpeckle", 0, 64, " px"],
  ["cornerThreshold", 1, 180, "°"], ["spliceThreshold", 1, 90, "°"],
  ["layerDifference", 1, 64, ""], ["lengthThreshold", 1, 64, " px"], ["pathPrecision", 1, 12, ""],
] as const;

export function toFormFields(mode: Mode, bg: RemoveBgSettings, vec: VectorizeSettings): Record<string, string> {
  if (mode === "removebg") {
    return { model: bg.model, alphaMatting: String(bg.alphaMatting), postProcess: String(bg.postProcess) };
  }
  return Object.fromEntries(Object.entries(vec).map(([k, v]) => [k, String(v)]));
}

export function summarize(c: Copy, settings: RemoveBgSettings | VectorizeSettings) {
  if ("model" in settings) {
    return [MODELS.find(m => m.id === settings.model)?.name, settings.alphaMatting && c.matting,
      settings.postProcess && c.cleanup].filter(Boolean).join(" · ");
  }
  return [c[presetOf(settings) ?? "custom"], c[settings.colormode], c[settings.curveMode]].join(" · ");
}

export function RemoveBgPanel({ value, onChange, limitedModels }: { limitedModels: boolean; value: RemoveBgSettings; onChange: (v: RemoveBgSettings) => void }) {
  const { c } = useCopy();
  return <div className="options">
    <fieldset>
      <legend>{c.model}</legend>
      <div className="model-list" role="radiogroup" aria-label={c.model}>
        {MODELS.filter(m => !limitedModels || m.id !== "isnet-general-use").map(m => <Choice key={m.id} checked={value.model === m.id}
          onSelect={() => onChange({ ...value, model: m.id })}
          title={m.name} blurb={c[m.blurb]} tag={c[m.tag]} tagTone={m.tone} />)}
      </div>
    </fieldset>
    <div className="switches">
      <Switch label={c.matting} hint={c.mattingHint} checked={value.alphaMatting}
        onChange={alphaMatting => onChange({ ...value, alphaMatting })} />
      <Switch label={c.cleanup} hint={c.cleanupHint} checked={value.postProcess}
        onChange={postProcess => onChange({ ...value, postProcess })} />
    </div>
  </div>;
}

export function VectorizePanel({ value, onChange }: { value: VectorizeSettings; onChange: (v: VectorizeSettings) => void }) {
  const { c } = useCopy();
  const [tuning, setTuning] = useState(false);
  const preset = presetOf(value);
  return <div className="options">
    <fieldset>
      <legend>{c.colors}</legend>
      <Segmented label={c.colors} className="w-full" value={value.colormode}
        onChange={colormode => onChange({ ...value, colormode })}
        options={[{ value: "color", label: c.color }, { value: "binary", label: c.binary }]} />
    </fieldset>
    <fieldset>
      <legend>{c.style}{!preset && " · " + c.custom}</legend>
      <div className="model-list" role="radiogroup" aria-label={c.style}>
        {VEC_PRESETS.map(p => <Choice key={p.id} checked={preset === p.id}
          onSelect={() => onChange({ ...value, ...p.values })} title={c[p.id]} blurb={c[`${p.id}Desc`]} />)}
      </div>
    </fieldset>
    <Switch label={c.compact} hint={c.compactHint} checked={value.pathPrecision <= 2}
      onChange={on => onChange({ ...value, pathPrecision: on ? 2 : DEFAULT_VECTORIZE.pathPrecision })}/>
    <Disclosure open={tuning} onToggle={() => setTuning(!tuning)} label={c.advanced}>
      <fieldset>
        <legend>{c.layers}</legend>
        <Segmented label={c.layers} className="w-full" value={value.hierarchical}
          onChange={hierarchical => onChange({ ...value, hierarchical })}
          options={[{ value: "stacked", label: c.stacked }, { value: "cutout", label: c.cutLayer }]} />
      </fieldset>
      <fieldset>
        <legend>{c.curves}</legend>
        <Segmented label={c.curves} className="w-full" value={value.curveMode}
          onChange={curveMode => onChange({ ...value, curveMode })}
          options={[{ value: "spline", label: c.spline }, { value: "polygon", label: c.polygon }, { value: "pixel", label: c.pixel }]} />
      </fieldset>
      {VEC_SLIDERS.map(([key,min,max,unit]) => <Slider key={key} label={c[key]} hint={c[`${key}Hint`]}
        min={min} max={max} value={value[key]} format={v => v + unit} onChange={v => onChange({ ...value, [key]: v })} />)}
      <Button size="sm" variant="ghost" icon={<IconRefresh />} disabled={JSON.stringify(value) === JSON.stringify(DEFAULT_VECTORIZE)}
        onClick={() => onChange(DEFAULT_VECTORIZE)}>{c.reset}</Button>
    </Disclosure>
  </div>;
}
