#!/bin/sh
# Runs promptfoo under Bun without its telemetry, updates and sharing. `run.sh eval --filter-providers none`
set -eu
cd "$(dirname "$0")"
export PATH="$PWD/.work/bin:$PATH" PROMPTFOO_CONFIG_DIR="$PWD/.work/promptfoo"
# The sandbox closes the home folder, so Git must not look for its settings there.
export GIT_CONFIG_GLOBAL=/dev/null TMPDIR=/private/tmp/norm-evals
export PROMPTFOO_DISABLE_TELEMETRY=1 PROMPTFOO_DISABLE_UPDATE=1 PROMPTFOO_DISABLE_SHARING=1 PROMPTFOO_DISABLE_REMOTE_GENERATION=true
exec bun --bun node_modules/.bin/promptfoo "$@"
