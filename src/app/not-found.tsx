import { useCopy } from "./i18n";

export default function NotFound() {
  const { c } = useCopy();
  return <main className="message wrap">
    <p className="eyebrow">404 / Pixelforge</p>
    <h1>{c.missing}</h1>
    <a className="btn btn-primary" href="/">{c.return}</a>
  </main>;
}
