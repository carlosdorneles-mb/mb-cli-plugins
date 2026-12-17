#!/usr/bin/env bash
# Installs mb and mbkit on the CI runner, side by side, so plugins find mbkit
# next to mb. The mb repository publishes no release binaries yet, so this
# builds them from a pinned tag; switch to "gh release download" once releases
# exist. The mb repository is private: GH_TOKEN needs read access to it.
set -euo pipefail

repo=${MB_CLI_REPO:-mercadobitcoin/mb-cli}
# A pinned tag, not a moving branch: the CI must not pick up an unreviewed mb.
ref=${MB_CLI_REF:?set MB_CLI_REF to the mb tag to build}
dest=${MB_INSTALL_DIR:-$HOME/.local/bin}

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

gh repo clone "$repo" "$work/mb-cli" -- --quiet --depth 1 --branch "$ref"
make --no-print-directory -C "$work/mb-cli" build

mkdir -p "$dest"
install -m 0755 "$work/mb-cli/bin/mb" "$work/mb-cli/bin/mbkit" "$dest/"

if [ -n "${GITHUB_PATH:-}" ]; then
  echo "$dest" >> "$GITHUB_PATH"
fi

"$dest/mb" --version
