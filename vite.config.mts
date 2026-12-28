import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { build, defineConfig, type Plugin } from "vite";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

/**
 * `go:embed all:dist` needs the directory to hold a file even before the first build,
 * so the placeholder that keeps it in git is put back after `emptyOutDir` removes it.
 */
function keepPlaceholder(): Plugin {
  return {
    name: "pixelforge:keep-dist-placeholder",
    closeBundle() {
      writeFileSync(here("./internal/web/dist/.gitkeep"), "");
    },
  };
}

// Open 0.12.5 tabs import the ZIP writer only on their first download. Build
// that module from the same patched dependency as the current editor. Keeping
// it standalone avoids changing the main entry or requiring a page reload.
function previousBatchZip(): Plugin {
  return {
    name: "pixelforge-previous-batch-zip",
    apply: "build",
    async closeBundle() {
      await build({
        configFile: false,
        publicDir: false,
        build: {
          outDir: here("./internal/web/dist/assets"),
          emptyOutDir: false,
          lib: {
            entry: here("./src/previous-batch-zip.ts"),
            formats: ["es"],
            fileName: () => "browser-BdNxG6Zp.js",
          },
        },
      });
    },
  };
}

// Go owns the HTML and the routes; Vite only compiles what the browser loads. The page
// to mount and what it needs from the deployment arrive as data attributes on `#app`,
// written by Go at request time (internal/web/templates/document.html).
export default defineConfig({
  publicDir: "public",
  resolve: { alias: { "@": here("./src") } },
  plugins: [keepPlaceholder(), previousBatchZip()],
  build: {
    outDir: "internal/web/dist",
    emptyOutDir: true,
    // Go reads the hashed names from here instead of guessing them.
    manifest: true,
    // Fonts and images stay files: a `data:` URL would be one more thing the CSP has to
    // allow, and would make every stylesheet heavier for nothing.
    assetsInlineLimit: 0,
    rollupOptions: {
      input: "src/main.tsx",
      // `"use client"` at the top of the shared KaiCorp components meant something to
      // Next; to a plain bundle it is an inert string, which is all this says.
      onwarn(warning, warn) {
        if (warning.code === "MODULE_LEVEL_DIRECTIVE") return;
        warn(warning);
      },
    },
  },
});
