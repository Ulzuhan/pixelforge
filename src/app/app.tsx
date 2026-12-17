import { ToolHeader, SignIn, useNavigation } from "../suite/ToolHeader";
import { useLayoutEffect } from "react";
import { Footer } from "@/components/footer";
import { accountLink, useCopy } from "./i18n";
import { KaiCorpAccountMenu } from "@/components/kaicorp-account-menu";
import { Landing } from "@/components/landing";
import { Tool } from "@/components/tool/tool";
import NotFound from "@/app/not-found";
import type { PageConfig } from "@/app/config";
import { ErrorBoundary, GlobalError, PageError } from "@/app/error-page";

/**
 * The frame every page shares: what `app/layout.tsx` was under Next.
 *
 * The account is resolved by Go with the request — the same answer the server layout
 * used to compute — so the header comes out with the right name on the first paint,
 * without a request of its own. The account menu is the chrome common to the KaiCorp
 * apps, in the same place in all of them.
 */
export function App({ config }: { config: PageConfig }) {
  const { labels } = useNavigation();
  const { account } = config;
  const { c, lang } = useCopy();
  useLayoutEffect(() => {
    document.documentElement.lang = lang;
    const title = config.page === "not-found" ? c.missing : config.page === "tool" ? c.editor : c.hero + " " + c.hero2;
    document.title = title + " — Pixelforge";
    document.querySelector('meta[name="description"]')?.setAttribute("content", c.lead);
  }, [lang, c, config.page]);
  return (
    <ErrorBoundary fallback={(reset) => <GlobalError reset={reset} />}>
      <ToolHeader
        current="pixelforge"
        languageNote=""
        showSwitcher={config.footerLinks}
        signedIn={Boolean(account)}
      >
        <div className="flex items-center gap-2">
          {account ? (
            <KaiCorpAccountMenu labels={labels} email={account.email} name={account.name} accountUrl={accountLink(config.accountUrl, lang)} />
          ) : (
            <SignIn />
          )}
        </div>
      </ToolHeader>
      <ErrorBoundary fallback={(reset, error) => <PageError error={error} reset={reset} />}>
        <Page config={config} />
      </ErrorBoundary>
      <Footer showLinks={config.footerLinks} />
    </ErrorBoundary>
  );
}

/**
 * The front door, decided by Go: a stranger gets the landing page, somebody signed in
 * gets the tool, and any other address the not-found page (with a real 404). `?sso=1`
 * is answered by Go with a redirect before any of this loads.
 */
function Page({ config }: { config: PageConfig }) {
  switch (config.page) {
    case "landing":
      return (
        <Landing
          enrollUrl={config.enrollUrl}
          accountSessionUrl={config.accountSessionUrl}
          signedOut={config.signedOut}
          signinError={config.signinError}
        />
      );
    case "tool":
      return <Tool limitedModels={config.limitedModels} />;
    default:
      return <NotFound />;
  }
}
