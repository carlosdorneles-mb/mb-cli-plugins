#!/bin/sh
set -eu

# Binaries are named after GOOS and GOARCH, so map uname to those names.
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "unsupported system: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

exec "$MB_PLUGIN_DIR/bin/software-$os-$arch" installed "$@"
