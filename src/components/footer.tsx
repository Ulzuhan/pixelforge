import { useCopy } from "@/app/i18n";
import catalog from "@/suite/catalog.json";

export function Footer({ showLinks }: { showLinks: boolean }) {
  const { c, lang, text } = useCopy();
  const labs = "https://kaicorplabs.com/" + (lang === "en" ? "" : lang + "/");
  return <footer>
    <div className="wrap footer-inner">
      <a href={labs}><img src="/kaicorp-mark.png" alt="" width="18" height="18" />
        {c.by} <strong>KaiCorp Labs</strong></a>
      {showLinks && <nav aria-label={text("toolsLabel")}>
        {catalog.services.map(({ slug, url, app_path, name }) => slug === "pixelforge"
          ? <strong key={slug} aria-current="page">{name}</strong>
          : <a key={slug} href={app_path ? url + app_path + "?lang=" + lang : url}>{name}</a>)}
        <a href={"https://account.kaicorplabs.com/?lang=" + lang}>{text("myAccount")}</a>
        <a href={labs + "privacy/"}>{c.privacy}</a>
      </nav>}
      <a href="https://github.com/Ulzuhan/pixelforge">{c.source}</a>
    </div>
  </footer>;
}
