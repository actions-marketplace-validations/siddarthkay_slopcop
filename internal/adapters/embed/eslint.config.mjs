// The configuration SlopCop judges JavaScript and TypeScript with.
//
// It is not the repository's own eslint config. SlopCop asks every repo in the
// organisation the same questions, and only the ones that are about slop: how
// hard is this to read, does it say the same thing twice, was the error thrown
// away, is there a conversation left in the comments. Style, imports, framework
// rules and accessibility all stay with the repository.
//
// The plugins are resolved from the pinned toolchain, not from the repository,
// so a project with no node_modules is still linted.
import sonarjs from "eslint-plugin-sonarjs";
import unicorn from "eslint-plugin-unicorn";
import tseslint from "typescript-eslint";

export default [
  {
    files: ["**/*.js", "**/*.jsx", "**/*.mjs", "**/*.cjs", "**/*.ts", "**/*.tsx", "**/*.mts", "**/*.cts"],
    ignores: ["**/node_modules/**", "**/dist/**", "**/build/**", "**/*.min.js"],
    languageOptions: {
      ecmaVersion: "latest",
      sourceType: "module",
      parser: tseslint.parser,
      parserOptions: { ecmaFeatures: { jsx: true } },
    },
    plugins: {
      sonarjs,
      unicorn,
      "@typescript-eslint": tseslint.plugin,
    },
    linterOptions: { reportUnusedDisableDirectives: "warn" },
    rules: {
      // Shape.
      complexity: ["warn", 20],
      "max-depth": ["warn", 5],
      "max-params": ["warn", 6],
      "max-lines-per-function": ["warn", { max: 80, skipComments: true, skipBlankLines: true }],
      "max-nested-callbacks": ["warn", 4],

      // Not the simplest form of itself.
      "no-else-return": ["warn", { allowElseIf: false }],
      "no-lonely-if": "warn",
      "no-unneeded-ternary": "warn",
      "no-nested-ternary": "warn",
      "no-useless-return": "warn",
      "no-useless-rename": "warn",
      "no-useless-concat": "warn",
      "no-useless-constructor": "warn",

      // Errors thrown away.
      "no-empty": ["warn", { allowEmptyCatch: false }],
      // no-empty reports every empty block in the same words. This marks the
      // ones that are the body of a catch, so the adapter can tell an error
      // thrown away from an if with nothing in it. It is never reported itself.
      "no-restricted-syntax": ["warn", "CatchClause > BlockStatement[body.length=0]"],
      "no-empty-function": ["warn", { allow: ["arrowFunctions"] }],
      "no-useless-catch": "warn",

      // Left behind.
      "no-console": "warn",
      "no-debugger": "error",
      "no-warning-comments": ["warn", { terms: ["todo", "fixme", "xxx", "hack"], location: "anywhere" }],

      // Types.
      "@typescript-eslint/no-explicit-any": "warn",

      // Sonar's readability set: the closest thing in the JavaScript world to
      // "is this the simplest form of itself".
      "sonarjs/cognitive-complexity": ["warn", 20],
      "sonarjs/no-identical-functions": "warn",
      "sonarjs/no-duplicated-branches": "warn",
      "sonarjs/no-redundant-boolean": "warn",
      "sonarjs/no-collapsible-if": "warn",
      "sonarjs/no-redundant-jump": "warn",
      "sonarjs/no-small-switch": "warn",
      "sonarjs/prefer-immediate-return": "warn",
      "sonarjs/prefer-single-boolean-return": "warn",
      "sonarjs/no-inverted-boolean-check": "warn",
      "sonarjs/no-identical-conditions": "error",
      "sonarjs/no-all-duplicated-branches": "error",

      // A disable comment that names no rule hides every finding above from
      // then on, including the ones nobody has thought of yet.
      "unicorn/no-abusive-eslint-disable": "warn",

      "unicorn/no-useless-undefined": "warn",
      "unicorn/prefer-ternary": "off",
      "unicorn/no-lonely-if": "warn",
    },
  },
];
