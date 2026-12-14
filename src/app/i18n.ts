import { useNavigation } from "@/suite/ToolHeader";
import en from "@/locales/en.json";
import es from "@/locales/es.json";
import fr from "@/locales/fr.json";
import de from "@/locales/de.json";

type Locale = ReturnType<typeof useNavigation>["lang"];
export type Copy = typeof en;
const translations = { en, es, fr, de } satisfies Record<Locale, Copy>;

export function useCopy() {
  const { lang, text } = useNavigation();
  return { c: translations[lang], lang, text };
}

// Custom identity providers own their URLs, including any signed query parameters.
export function accountLink(href: string | null | undefined, lang: Locale) {
  if (!href) return href;
  const url = new URL(href);
  if (url.origin !== "https://account.kaicorplabs.com") return href;
  url.searchParams.set("lang", lang);
  if (url.pathname === "/registro" && location.origin === "https://pixel.kaicorplabs.com" && !url.searchParams.has("next"))
    url.searchParams.set("next", location.origin + "/");
  return url.href;
}
