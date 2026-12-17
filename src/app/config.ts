/**
 * What a page knows before it has asked the API anything, as Go wrote it on `#app`.
 *
 * Under Next the layout and the front page were server components that read the
 * session cookie and the environment; here the same answers arrive as `data-*`
 * attributes, resolved by Go for this request (the keys are documented in
 * `internal/page/page.go`). Nothing in them is secret from whoever loads the page:
 * it is their own account and the links the page would have rendered anyway.
 */
export type PageName = "landing" | "tool" | "not-found";

export interface Account {
  email: string;
  name: string | null;
}

export interface PageConfig {
  page: PageName;
  /** The signed-in account, or null for a stranger. */
  account: Account | null;
  /** The provider's account page (PIXELFORGE_ACCOUNT_URL), when the deployment publishes one. */
  accountUrl: string | null;
  /** Where to ask for an account (PIXELFORGE_ENROLL_URL); landing only. */
  enrollUrl: string | null;
  /** The provider's session probe; landing only, and only with OIDC configured. */
  accountSessionUrl: string | null;
  /** KAICORP_FOOTER_LINKS: the app switcher and the footer's links. */
  limitedModels: boolean;
  footerLinks: boolean;
  /** `?error=signin`: the last sign-in failed. */
  signinError: boolean;
  /** `?signed_out=1`: this visit comes right after signing out. */
  signedOut: boolean;
}

const PAGES: readonly PageName[] = ["landing", "tool", "not-found"];

/**
 * Only absolute http(s) links leave the page. Go already writes nothing else (the
 * server validates these variables), but a link someone will type a password behind
 * is worth the second look.
 */
function link(raw: string | undefined): string | null {
  if (!raw) return null;
  try {
    const url = new URL(raw);
    return url.protocol === "https:" || url.protocol === "http:" ? url.toString() : null;
  } catch {
    return null;
  }
}

export function readPageConfig(root: HTMLElement): PageConfig {
  const d = root.dataset;
  const page = PAGES.includes(d.page as PageName) ? (d.page as PageName) : "not-found";
  const email = d.email?.trim() ?? "";
  return {
    page,
    account: d.signedIn === "1" && email ? { email, name: d.name?.trim() || null } : null,
    accountUrl: link(d.accountUrl),
    enrollUrl: link(d.enrollUrl),
    accountSessionUrl: link(d.accountSessionUrl),
    limitedModels: d.limitedModels === "1",
    footerLinks: d.footerLinks === "1",
    signinError: Boolean(d.error),
    signedOut: d.signedOut === "1",
  };
}
