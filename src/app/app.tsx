import { KaiCorpFooter } from "@/components/kaicorp-footer";
import { KaiCorpHeader } from "@/components/kaicorp-header";
import { KaiCorpAccountMenu } from "@/components/kaicorp-account-menu";
import { KaiCorpThemeToggle } from "@/components/kaicorp-theme-toggle";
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
  const { account } = config;
  return (
    <ErrorBoundary fallback={(reset) => <GlobalError reset={reset} />}>
      <KaiCorpHeader
        app="Pixelforge"
        current="pixelforge"
        showSwitcher={config.footerLinks}
        signedIn={Boolean(account)}
      >
        <div className="flex items-center gap-2">
          {account ? (
            <KaiCorpAccountMenu email={account.email} name={account.name} accountUrl={config.accountUrl} />
          ) : (
            <a href="/api/auth/login" className="btn btn-secondary btn-sm">
              Sign in
            </a>
          )}
          <KaiCorpThemeToggle />
        </div>
      </KaiCorpHeader>
      <ErrorBoundary fallback={(reset, error) => <PageError error={error} reset={reset} />}>
        <Page config={config} />
      </ErrorBoundary>
      <KaiCorpFooter current="pixelforge" showLinks={config.footerLinks} />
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
      return <Tool />;
    default:
      return <NotFound />;
  }
}
