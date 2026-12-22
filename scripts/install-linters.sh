#!/bin/sh
# Installs the linters SlopCop hands structure to, laid out as the toolchain
# directory it looks in. The container image and the action both run this, so a
# verdict does not depend on which of them asked.
#
#   install-linters.sh <directory> all
#   install-linters.sh <directory> eslint golangci-lint
set -eu

GOLANGCI_VERSION=2.16.0
RUFF_VERSION=0.17.7
SEMGREP_VERSION=1.189.0
# eslint 10 and this unicorn need Node 22.13 or newer.
ESLINT_VERSION=10.17.0
ESLINT_SONARJS_VERSION=4.2.3
ESLINT_UNICORN_VERSION=81.0.2
TYPESCRIPT_ESLINT_VERSION=8.77.0
# typescript-eslint 8 accepts nothing from 6.1 up.
TYPESCRIPT_VERSION=5.9.3

here=$(cd "$(dirname "$0")" && pwd)
dir=$1
shift
[ "$*" = all ] && set -- eslint golangci-lint ruff semgrep
mkdir -p "$dir/bin"

# Each Python tool gets its own environment, so neither touches the system's.
python_tool() {
  python3 -m venv "$dir/$1"
  "$dir/$1/bin/pip" install --quiet --disable-pip-version-check "$1==$2"
  ln -sf "$dir/$1/bin/$1" "$dir/bin/$1"
}

golangci_lint() {
  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
  name="golangci-lint-$GOLANGCI_VERSION-$os-$arch"
  curl -fsSL --retry 5 --retry-all-errors -o "$dir/golangci-lint.tar.gz" \
    "https://github.com/golangci/golangci-lint/releases/download/v$GOLANGCI_VERSION/$name.tar.gz"
  tar xzf "$dir/golangci-lint.tar.gz" -C "$dir" "$name/golangci-lint"
  mv "$dir/$name/golangci-lint" "$dir/bin/golangci-lint"
  rm "$dir/golangci-lint.tar.gz"
}

# The config goes inside the same directory as node_modules because eslint
# resolves a plugin from where the config is, not from the repository it scans.
eslint() {
  # On an older Node the install succeeds and eslint then fails on the first
  # file it is given, which reads as a broken adapter and not a missing runtime.
  if ! node -e 'const [major, minor] = process.versions.node.split(".").map(Number); process.exit(major > 22 || (major === 22 && minor >= 13) ? 0 : 1)'; then
    echo "eslint $ESLINT_VERSION needs Node 22.13 or newer, and this is $(node --version)" >&2
    exit 1
  fi
  npm install --silent --no-audit --no-fund --prefix "$dir" \
    "eslint@$ESLINT_VERSION" \
    "eslint-plugin-sonarjs@$ESLINT_SONARJS_VERSION" \
    "eslint-plugin-unicorn@$ESLINT_UNICORN_VERSION" \
    "typescript-eslint@$TYPESCRIPT_ESLINT_VERSION" \
    "typescript@$TYPESCRIPT_VERSION"
  ln -sf "$dir/node_modules/.bin/eslint" "$dir/bin/eslint"
  mkdir -p "$dir/share/slopcop"
  cp "$here/../internal/adapters/embed/eslint.config.mjs" "$dir/share/slopcop/"
}

for linter in "$@"; do
  case "$linter" in
    eslint) eslint ;;
    golangci-lint) golangci_lint ;;
    ruff) python_tool ruff "$RUFF_VERSION" ;;
    semgrep) python_tool semgrep "$SEMGREP_VERSION" ;;
    *)
      echo "unknown linter '$linter': want eslint, golangci-lint, ruff, semgrep or all" >&2
      exit 1
      ;;
  esac
done
