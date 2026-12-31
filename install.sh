#!/bin/sh
# Install nexus-omp without npm: downloads a prebuilt release binary when
# available, otherwise falls back to the bundled single-file Node script.
#   curl -fsSL https://raw.githubusercontent.com/gaoxiang89/nexus-omp/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/gaoxiang89/nexus-omp/main/install.sh | sh -s -- on --default
set -eu

REPO="${NEXUS_OMP_REPO:-gaoxiang89/nexus-omp}"
REF="${NEXUS_OMP_REF:-main}"
BASE_URL="${NEXUS_OMP_BASE_URL:-https://raw.githubusercontent.com/${REPO}/${REF}}"
if [ -n "${NEXUS_OMP_RELEASE_URL:-}" ]; then
  RELEASE_BASE="$NEXUS_OMP_RELEASE_URL"
elif [ "$REF" = "main" ]; then
  RELEASE_BASE="https://github.com/${REPO}/releases/latest/download"
else
  RELEASE_BASE="https://github.com/${REPO}/releases/download/${REF}"
fi

die() {
  printf 'nexus-omp install: %s\n' "$*" >&2
  exit 1
}

try_download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2" 2>/dev/null
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1" 2>/dev/null
  else
    return 1
  fi
}

HOME_DIR="${HOME:-${USERPROFILE:-}}"
[ -n "$HOME_DIR" ] || die "HOME is not set"
command -v node >/dev/null 2>&1 || die "Node.js >= 22 is required (Nexus CLI's key export runs via Node)."
BIN_DIR="${NEXUS_OMP_BIN_DIR:-$HOME_DIR/.local/bin}"
mkdir -p "$BIN_DIR"

print_path_hint() {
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
}

install_script_mode() {
  src="$1"
  shift
  tmp="$BIN_DIR/.nexus-omp-script.$$"
  cp "$src" "$tmp"
  target="$BIN_DIR/nexus-omp.mjs"
  mv "$tmp" "$target"
  chmod +x "$target" 2>/dev/null || true
  printf '#!/bin/sh\nexec node "%s" "$@"\n' "$target" > "$BIN_DIR/nexus-omp"
  chmod +x "$BIN_DIR/nexus-omp" 2>/dev/null || true
  if [ "${OS:-}" = "Windows_NT" ] || [ -n "${WINDIR:-}" ]; then
    win_target="$target"
    if command -v cygpath >/dev/null 2>&1; then
      win_target=$(cygpath -w "$target")
    fi
    printf '@echo off\r\nnode "%s" %%*\r\n' "$win_target" > "$BIN_DIR/nexus-omp.cmd"
  fi
  printf 'Installed nexus-omp (Node script) -> %s\n' "$target"
  print_path_hint
  if [ "$#" -gt 0 ]; then
    exec node "$target" "$@"
  fi
  printf 'Next: run `nexus-omp on` (or `nexus-omp on --default`), then `omp models nexus`.\n'
}

# Prefer the local checkout when this script is run from a cloned repository.
SCRIPT_DIR=""
if [ -n "${0:-}" ] && [ -f "$0" ]; then
  SCRIPT_DIR=$(cd "$(dirname "$0")" 2>/dev/null && pwd || true)
fi
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/bin/nexus-omp.mjs" ]; then
  local_src="$SCRIPT_DIR/bin/nexus-omp.mjs"
  if [ -f "$SCRIPT_DIR/dist/nexus-omp.mjs" ]; then
    local_src="$SCRIPT_DIR/dist/nexus-omp.mjs"
  fi
  install_script_mode "$local_src" "$@"
  exit $?
fi

# Detect platform for release binaries.
OS_NAME=$(uname -s 2>/dev/null | tr '[:upper:]' '[:lower:]' || true)
case "$OS_NAME" in
  mingw*|msys*|cygwin*|windows*|*nt*) OS_NAME=windows ;;
  darwin*) OS_NAME=darwin ;;
  linux*) OS_NAME=linux ;;
  *) OS_NAME="" ;;
esac
ARCH_NAME=$(uname -m 2>/dev/null || true)
case "$ARCH_NAME" in
  x86_64|amd64) ARCH_NAME=amd64 ;;
  aarch64|arm64) ARCH_NAME=arm64 ;;
  *) ARCH_NAME="" ;;
esac

if [ -n "$OS_NAME" ] && [ -n "$ARCH_NAME" ]; then
  ASSET="nexus-omp-${OS_NAME}-${ARCH_NAME}"
  if [ "$OS_NAME" = "windows" ]; then
    ASSET="${ASSET}.exe"
  fi
  tmp_bin="$BIN_DIR/.nexus-omp-download.$$"
  if try_download "$RELEASE_BASE/$ASSET" "$tmp_bin"; then
    tmp_sums="$tmp_bin.sums"
    if try_download "$RELEASE_BASE/SHA256SUMS" "$tmp_sums"; then
      expected=$(awk -v asset="$ASSET" '$2==asset {print $1; exit}' "$tmp_sums" || true)
      if [ -n "$expected" ]; then
        actual=""
        hash_input=$(printf '%s' "$tmp_bin" | tr '\\' '/')
        if command -v sha256sum >/dev/null 2>&1; then
          actual=$(sha256sum "$hash_input" | awk '{print $1}')
        elif command -v shasum >/dev/null 2>&1; then
          actual=$(shasum -a 256 "$hash_input" | awk '{print $1}')
        fi
        if [ -n "$actual" ] && [ "$actual" != "$expected" ]; then
          rm -f "$tmp_bin" "$tmp_sums"
          die "checksum mismatch for $ASSET"
        fi
      fi
      rm -f "$tmp_sums"
    fi
    if [ "$OS_NAME" = "windows" ]; then
      target="$BIN_DIR/nexus-omp.exe"
      mv "$tmp_bin" "$target"
      chmod +x "$target" 2>/dev/null || true
      printf '@echo off\r\n"%%~dp0nexus-omp.exe" %%*\r\n' > "$BIN_DIR/nexus-omp.cmd"
      # Replace any previous JS POSIX launcher so Git Bash also runs the binary.
      unix_target=$(printf '%s' "$target" | tr '\\' '/')
      if command -v cygpath >/dev/null 2>&1; then
        unix_target=$(cygpath -u "$target" 2>/dev/null || printf '%s' "$unix_target")
      fi
      printf '#!/bin/sh\nexec "%s" "$@"\n' "$unix_target" > "$BIN_DIR/nexus-omp"
      chmod +x "$BIN_DIR/nexus-omp" 2>/dev/null || true
    else
      target="$BIN_DIR/nexus-omp"
      mv "$tmp_bin" "$target"
      chmod 755 "$target" 2>/dev/null || true
    fi
    printf 'Installed nexus-omp (%s/%s) -> %s\n' "$OS_NAME" "$ARCH_NAME" "$target"
    print_path_hint
    if [ "$#" -gt 0 ]; then
      exec "$target" "$@"
    fi
    printf 'Next: run `nexus-omp on` (or `nexus-omp on --default`), then `omp models nexus`.\n'
    exit 0
  fi
  rm -f "$tmp_bin"
fi

# Fallback: bundled single-file JS from the latest release, then raw main.
tmp_js="$BIN_DIR/.nexus-omp-script-download.$$"
if try_download "$RELEASE_BASE/nexus-omp.mjs" "$tmp_js"; then
  :
elif try_download "$BASE_URL/bin/nexus-omp.mjs" "$tmp_js"; then
  :
else
  rm -f "$tmp_js"
  die "failed to download nexus-omp from $RELEASE_BASE or $BASE_URL"
fi
install_script_mode "$tmp_js" "$@"
