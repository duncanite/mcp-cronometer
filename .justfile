# This file is the project's own.
# Add recipes leveraging provided `do` ready-made recipes, or create your own.
# The import must be kept: it mounts every shared limen task under `just do ...`.
import '.limen/just/main.just'

# The FIRST recipe defined here becomes `just`'s default.
lint: do::lint::default do::lint::go::default
fix: do::fix::default do::fix::go::default
test: do::test::go::unit do::test::go::race do::test::go::cover
security: do::security::default do::security::go::default

# The Claude Desktop extension: this Mac's release build and its manifest, as
# one .mcpb file under .build/.
package: do::build::go::release
    #!/usr/bin/env bash
    set -euo pipefail
    # The bundle holds the build of the machine that packs it, and its
    # manifest says macOS.
    [ "$(uname -s)" = Darwin ] || { echo "package: the extension is packed on macOS" >&2; exit 1; }
    described=$(git describe --tags --match 'v[0-9]*' --always --dirty)
    case "$described" in
        v[0-9]*) version=${described#v} ;;
        # No release yet: a version below every release, that names the commit.
        *) version="0.0.0-g${described}" ;;
    esac
    stage="$LIMEN_BUILD/extension"
    bundle="$LIMEN_BUILD/mcp-cronometer.mcpb"
    rm -rf "$stage" "$bundle"
    mkdir -p "$stage/server"
    cp "$LIMEN_BUILD/mcp-cronometer" "$stage/server/mcp-cronometer"
    sed "s/\"version\": \"0.0.0\"/\"version\": \"${version}\"/" extension/manifest.json >"$stage/manifest.json"
    grep -q "\"version\": \"${version}\"" "$stage/manifest.json"
    (cd "$stage" && zip -q -r -X "$bundle" manifest.json server)
    echo "→ $bundle (${version})"
