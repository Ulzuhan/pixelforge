import { Fragment } from "react";
import { useCopy } from "@/app/i18n";
import { Button } from "../ui";
import { IconCheck, IconCopy, IconDownload, IconExternal, IconTrash } from "../icons";
import type { JobResult } from "./use-job";
import { formatBytes, formatDims, formatSeconds } from "./format";
import { summarize } from "./settings";

export function ResultCard({ result, onCopy, onClear, stale }: {
  result: JobResult; onCopy: () => void; onClear: () => void; stale: boolean;
}) {
  const { c, lang } = useCopy();
  const rows: Array<[string, string]> = [[c.size, formatBytes(result.bytes, lang)]];
  if (result.width && result.height) rows.push([c.dimensions, formatDims(result.width, result.height, lang)]);
  if (result.paths !== undefined) rows.push([c.paths, result.paths.toLocaleString(lang)]);
  rows.push([c.time, formatSeconds(result.ms, lang)], [c.settings, summarize(c, result.settings)]);
  return (
    <section className={"panel result pop" + (stale ? " stale" : "")} aria-label={c.result}>
      <h2><IconCheck /> <span role="status">{c.ready}</span></h2>
      {stale && <p className="text-sm text-warn">{c.stale}</p>}
      <a href={result.url} download={result.filename} className="btn btn-primary btn-lg w-full">
        <IconDownload /> {c.download} {result.kind.toUpperCase()}
      </a>
      <div className="result-actions">
        <Button size="sm" icon={<IconCopy />} onClick={onCopy} title={result.kind === "svg" ? c.copySvg : c.copy}>{c.copy}</Button>
        <a href={result.url} target="_blank" rel="noreferrer" className="btn btn-secondary btn-sm"><IconExternal /> {c.open}</a>
        <Button size="sm" variant="ghost" icon={<IconTrash />} onClick={onClear}>{c.clear}</Button>
      </div>
      <dl>
        {rows.map(([k, v]) => <Fragment key={k}><dt>{k}</dt><dd>{v}</dd></Fragment>)}
      </dl>
    </section>
  );
}
