// Package page is the contract between PixelForge's HTTP server (internal/httpapi)
// and its web bundle (internal/web). The server decides which page a request
// gets and with what data; the web bundle draws the HTML shell the React app
// mounts on and serves the built assets. Neither imports the other.
package page

import (
	"io"
	"net/http"
)

// Frame is one HTML response: the shell React mounts on.
type Frame struct {
	Status  int    // HTTP status: 200, or 404 for the not-found page
	Lang    string // <html lang>, "en"
	Nonce   string // CSP nonce for every <script> and <style> the shell emits
	NoIndex bool   // <meta name="robots" content="noindex">

	// Page is the React view to mount: "landing" (signed out), "tool" (signed in)
	// or "not-found".
	Page string

	// Data becomes data-* attributes on the mount element, read by the bundle.
	// Keys the server sets (empty values are omitted):
	//   limited-models       "1" when ISNet cannot run within the memory limit
	//   signed-in            "1" when there is a session
	//   editor               per-page account check for uploads and retries
	//   email, name          the signed-in account (name may be empty)
	//   account-url          the account page (PIXELFORGE_ACCOUNT_URL)
	//   enroll-url           sign-up link (PIXELFORGE_ENROLL_URL), landing only
	//   account-session-url  only with OIDC configured, landing only
	//   footer-links         "1" when KAICORP_FOOTER_LINKS is set
	//   public-host          PIXELFORGE_PUBLIC_HOST, for canonical/og URLs
	//   error                "signin" after a failed sign-in (?error=signin)
	//   signed-out           "1" after logout (?signed_out=1)
	Data map[string]string
}

// Renderer is implemented by internal/web.
type Renderer interface {
	// Render writes the full HTML document for f (not the status line).
	Render(w io.Writer, f Frame) error
	// Assets serves /assets/* (immutable, one year), the files of public/
	// (one hour) and the self-hosted fonts. Never .vite/.
	Assets() http.Handler
}
