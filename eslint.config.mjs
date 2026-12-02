import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";

/**
 * Lint for what Node still does here: the browser app, the build config and the HTTP
 * suites. The server is Go (`go vet` in CI).
 *
 * `src/lib` is the TypeScript of the retired Next server: not built or served any more,
 * kept only until the legacy is removed in its own change (`scripts/test-turnos.mjs`
 * and `scripts/rollback-baseline.py` still name files in it). It is ignored rather
 * than half-linted.
 */
export default tseslint.config(
  {
    ignores: ["node_modules/**", "internal/web/dist/**", "build/**", ".next/**", "src/lib/**"],
  },
  {
    files: ["src/**/*.{ts,tsx}", "vite.config.mts"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    plugins: { "react-hooks": reactHooks },
    languageOptions: { globals: { ...globals.browser } },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_", ignoreRestSiblings: true },
      ],
      // `try { sessionStorage… } catch {}`: storage that is not there is not an error.
      "no-empty": ["error", { allowEmptyCatch: true }],
    },
  },
  {
    files: ["scripts/**/*.mjs", "deploy/**/*.mjs"],
    extends: [js.configs.recommended],
    languageOptions: { globals: { ...globals.node } },
    rules: { "no-empty": ["error", { allowEmptyCatch: true }] },
  }
);
