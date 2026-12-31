#!/bin/sh
# Install nexus-omp without npm: from a local checkout or via curl:
#   curl -fsSL https://raw.githubusercontent.com/gaoxiang89/nexus-omp/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/gaoxiang89/nexus-omp/main/install.sh | sh -s -- on --default
set -eu

REPO="${NEXUS_OMP_REPO:-gaoxiang89/nexus-omp}"
REF="${NEXUS_OMP_REF:-main}"
BASE_URL="${NEXUS_OMP_BASE_URL:-https://raw.githubusercontent.com/${REPO}/${REF}}"

die() {
  printf 'nexus-omp install: %s\n' "$*" >&2
  exit 1
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    die "need curl or wget to download $1"
  fi
}

HOME_DIR="${HOME:-${USERPROFILE:-}}"
[ -n "$HOME_DIR" ] || die "HOME is not set"
command -v node >/dev/null 2>&1 || die "Node.js >= 22 is required. Install Node first."

BIN_DIR="${NEXUS_OMP_BIN_DIR:-$HOME_DIR/.local/bin}"
TARGET="$BIN_DIR/nexus-omp.mjs"
TMP="$TARGET.tmp.$$"
mkdir -p "$BIN_DIR"

# Prefer the local checkout when this script is run from a cloned repository.
SCRIPT_DIR=""
if [ -n "${0:-}" ] && [ -f "$0" ]; then
  SCRIPT_DIR=$(cd "$(dirname "$0")" 2>/dev/null && pwd || true)
fi
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/bin/nexus-omp.mjs" ]; then
  cp "$SCRIPT_DIR/bin/nexus-omp.mjs" "$TMP"
else
  download "$BASE_URL/bin/nexus-omp.mjs" "$TMP"
fi
mv "$TMP" "$TARGET"
chmod +x "$TARGET" 2>/dev/null || true

# POSIX launcher
printf '#!/bin/sh\nexec node "%s" "$@"\n' "$TARGET" > "$BIN_DIR/nexus-omp"
chmod +x "$BIN_DIR/nexus-omp" 2>/dev/null || true

# Windows cmd launcher when installed from Git Bash / MSYS on Windows
if [ "${OS:-}" = "Windows_NT" ] || [ -n "${WINDIR:-}" ]; then
  WIN_TARGET="$TARGET"
  if command -v cygpath >/dev/null 2>&1; then
    WIN_TARGET=$(cygpath -w "$TARGET")
  fi
  printf '@echo off\r\nnode "%s" %%*\r\n' "$WIN_TARGET" > "$BIN_DIR/nexus-omp.cmd"
fi

BIN_DIR_CHECK=$(printf '%s' "$BIN_DIR" | tr '\\' '/' | sed 's#/\+#/#g')
BIN_DIR_UNIX=""
if command -v cygpath >/dev/null 2>&1; then
  BIN_DIR_UNIX=$(cygpath -u "$BIN_DIR" 2>/dev/null | sed 's#/\+#/#g' || true)
fi
PATH_CHECK=$(printf '%s' "${PATH:-}" | tr '\\' '/' | sed 's#/\+#/#g')
PATH_HAS_BIN=0
case ":${PATH_CHECK}:" in
  *":$BIN_DIR_CHECK:"*) PATH_HAS_BIN=1 ;;
esac
if [ "$PATH_HAS_BIN" -eq 0 ] && [ -n "$BIN_DIR_UNIX" ]; then
  case ":${PATH_CHECK}:" in
    *":$BIN_DIR_UNIX:"*) PATH_HAS_BIN=1 ;;
  esac
fi
if [ "$PATH_HAS_BIN" -eq 0 ]; then
  printf 'Add %s to PATH, e.g.:\n  export PATH="%s:$PATH"\n' "$BIN_DIR" "$BIN_DIR"
fi

printf 'Installed nexus-omp -> %s\n' "$TARGET"

if [ "$#" -gt 0 ]; then
  exec node "$TARGET" "$@"
fi

cat <<EOF
Next: run \`nexus-omp on\` (or \`nexus-omp on --default\`), then \`omp models nexus\`.
EOF
