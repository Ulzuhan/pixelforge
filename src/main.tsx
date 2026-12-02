/**
 * The browser entry point: one bundle for the three pages.
 *
 * Go decides which page this is and writes it on `#app` (`data-page`), together with
 * what the page used to get from the server — the account and the links of the
 * deployment. There is no client router: every address is a request Go answers, so a
 * page that does not exist is a real 404 and never a blank screen of this app.
 */
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./app/fonts.css";
import "./app/globals.css";

import { App } from "./app/app";
import { readPageConfig } from "./app/config";

const root = document.getElementById("app");
if (root) {
  createRoot(root).render(
    <StrictMode>
      <App config={readPageConfig(root)} />
    </StrictMode>
  );
}
