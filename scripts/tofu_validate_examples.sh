#!/usr/bin/env sh

set -eu

ROOT_DIR=$(
  CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd
)

CLI_CONFIG="$ROOT_DIR/.tmp/tfdevrc"

"$ROOT_DIR/scripts/prepare_local_provider.sh" >/dev/null

for workspace in examples test/manual; do
  echo "Validating $workspace"
  (
    cd "$ROOT_DIR/$workspace"
    TF_CLI_CONFIG_FILE="$CLI_CONFIG" tofu validate
  )
done
