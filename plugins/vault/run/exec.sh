#!/bin/sh
set -eu

# Binaries are named after GOOS and GOARCH, so map uname to those names.
# The command inherits this environment, where a plain "os" or "arch" could be a
# variable of the person; the plugin removes every MB_PLUGIN_*.
case "$(uname -s)" in
  Linux) MB_PLUGIN_OS=linux ;;
  Darwin) MB_PLUGIN_OS=darwin ;;
  *) echo "unsupported system: $(uname -s)" >&2; exit 126 ;;
esac
case "$(uname -m)" in
  x86_64) MB_PLUGIN_ARCH=amd64 ;;
  aarch64|arm64) MB_PLUGIN_ARCH=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 126 ;;
esac

exec "$MB_PLUGIN_DIR/bin/vault-$MB_PLUGIN_OS-$MB_PLUGIN_ARCH" exec "$@"
