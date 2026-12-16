# This file is the project's own.
# Add recipes leveraging provided `do` ready-made recipes, or create your own.
# The import must be kept: it mounts every shared limen task under `just do ...`.
import '.limen/just/main.just'

# The FIRST recipe defined here becomes `just`'s default.
lint: do::lint::default do::lint::go::default
fix: do::fix::default do::fix::go::default
test: do::test::go::unit do::test::go::race do::test::go::cover
security: do::security::default do::security::go::default

# The version a build claims when no release names one. goreleaser's dry run
# looks for the extension under it (.release-go.yaml, snapshot.version_template).
DEV_VERSION := '0.0.0'
APP := 'mcp-cronometer.app'

# The server ships as a bundle because a notarization ticket is stapled to a
# bundle and to nothing smaller: a bare binary can be notarized and cannot
# carry the ticket. Signed ad hoc, unless APPLE_SIGN_IDENTITY names an
# identity, the Apple release lane's Developer ID Application (limen's
# book/releasing.md): that one is timestamped, as notarization requires.
# Hardened runtime either way, so that what is tested is what ships.
[doc('Build the server for Apple silicon into its signed bundle, .build/bundle/mcp-cronometer.app')]
bundle version=DEV_VERSION:
    #!/usr/bin/env bash
    set -euo pipefail
    [ "$(uname -s)" = Darwin ] || { echo "bundle: the bundle is made and signed on macOS" >&2; exit 1; }
    version='{{ version }}'
    GOOS=darwin GOARCH=arm64 BUILD_GO_LDFLAGS="-X main.version=${version}" just do build go release
    app="$LIMEN_BUILD/bundle/{{ APP }}"
    rm -rf "$LIMEN_BUILD/bundle"
    mkdir -p "$app/Contents/MacOS"
    cp "$LIMEN_BUILD/mcp-cronometer" "$app/Contents/MacOS/mcp-cronometer"
    chmod 0755 "$app/Contents/MacOS/mcp-cronometer"
    cp extension/Info.plist "$app/Contents/Info.plist"
    plutil -replace CFBundleVersion -string "$version" "$app/Contents/Info.plist"
    plutil -replace CFBundleShortVersionString -string "$version" "$app/Contents/Info.plist"
    identity="${APPLE_SIGN_IDENTITY:-}"
    if [ -n "$identity" ]; then
        codesign --force --options runtime --timestamp --sign "$identity" "$app"
    else
        codesign --force --options runtime --sign - "$app"
    fi
    just do apple-verify-signed "$app"

# The Claude Desktop extension, the release's asset: the bundle, notarized
# with its ticket stapled when the release lane signed it (`just do
# apple-notarize` has nothing to do for an ad hoc build), and the manifest,
# as one .mcpb file. zip, not ditto: the file is read by Claude Desktop, and
# the bundle has nothing a zip loses, no link and no attribute, which
# verify-assets holds by checking the bundle that comes out of it. Beside it,
# its SBOM, an SPDX JSON document by syft from the toolset, read off what was
# packed: syft does not look inside an .mcpb.
[doc('Pack the extension and its SBOM, .build/assets/mcp-cronometer_<version>_darwin_arm64.mcpb')]
package version=DEV_VERSION: (bundle version)
    #!/usr/bin/env bash
    set -euo pipefail
    version='{{ version }}'
    app="$LIMEN_BUILD/bundle/{{ APP }}"
    just do apple-notarize "$app"
    stage="$LIMEN_BUILD/extension"
    asset="$LIMEN_BUILD/assets/mcp-cronometer_${version}_darwin_arm64.mcpb"
    rm -rf "$stage" "$LIMEN_BUILD/assets"
    mkdir -p "$stage/server" "$LIMEN_BUILD/assets"
    ditto "$app" "$stage/server/{{ APP }}"
    jq --arg version "$version" '.version = $version' extension/manifest.json >"$stage/manifest.json"
    (cd "$stage" && zip -q -r -X "$asset" manifest.json server)
    SYFT_CHECK_FOR_APP_UPDATE=false SYFT_FILE_METADATA_CATALOGER_ENABLED=true \
        syft scan "dir:$stage" --source-name "${asset##*/}" -o "spdx-json=$asset.sbom.json"
    echo "→ $asset and ${asset##*/}.sbom.json"

# What goreleaser is handed must be the release: the extension of this
# version and its SBOM, which names the server's module, and nothing else.
# The extension holds the manifest and the bundle alone, the manifest the
# tree's own at this version; what is in the bundle is held by its signature.
# The manifest starts a server that is in it, built for Apple
# silicon, of this version by its own word and by its bundle's, signed
# (`just do apple-verify-signed`: Developer ID and timestamped on a release
# run, ad hoc accepted for a dry run) under the hardened runtime, with the
# notarization ticket stapled wherever the signature is Developer ID's.
[doc("Assert .build/assets/ holds this version's extension, and a server in it whose signature verifies")]
verify-assets version=DEV_VERSION:
    #!/usr/bin/env bash
    set -euo pipefail
    fail() { echo "verify-assets: $*" >&2; exit 1; }
    version='{{ version }}'
    asset="$LIMEN_BUILD/assets/mcp-cronometer_${version}_darwin_arm64.mcpb"
    [ -f "$asset" ] || fail "$asset is missing"
    count=$(find "$LIMEN_BUILD/assets" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')
    [ "$count" = 2 ] || fail "$LIMEN_BUILD/assets holds $count entries, and the release is the extension and its SBOM"
    sbom="$asset.sbom.json"
    [ -f "$sbom" ] || fail "$sbom is missing"
    jq -e '(.spdxVersion // "" | startswith("SPDX-")) and any(.packages[]; .name == "github.com/duncanite/mcp-cronometer")' "$sbom" >/dev/null ||
        fail "$sbom is not an SPDX document that names the server's module"
    unpacked="$LIMEN_BUILD/assets-verify"
    rm -rf "$unpacked"
    mkdir -p "$unpacked"
    unzip -q "$asset" -d "$unpacked"
    [ -f "$unpacked/manifest.json" ] || fail "$asset has no manifest.json at its root"
    declared=$(jq -r '.version' "$unpacked/manifest.json")
    [ "$declared" = "$version" ] || fail "the manifest is version '$declared', expected '$version'"
    held=$(cd "$unpacked" && find . -mindepth 1 -maxdepth 2 | LC_ALL=C sort | tr '\n' ' ')
    [ "$held" = './manifest.json ./server ./server/{{ APP }} ' ] || fail "the extension holds '$held', expected the manifest and server/{{ APP }} alone"
    odd=$(find "$unpacked" ! -type f ! -type d -print -quit)
    [ -z "$odd" ] || fail "$odd is neither a file nor a directory"
    jq --arg version "$version" '.version = $version' extension/manifest.json | cmp -s - "$unpacked/manifest.json" ||
        fail "the manifest is not extension/manifest.json at version $version"
    app="$unpacked/server/{{ APP }}"
    server="$app/Contents/MacOS/mcp-cronometer"
    # What Claude Desktop starts, and what the manifest names as the server,
    # are the binary in the bundle.
    # shellcheck disable=SC2016 # the manifest's own variable, to the letter: nothing for the shell to expand
    dirname='${__dirname}'
    for field in '.server.entry_point' '.server.mcp_config.command'; do
        named=$(jq -r "$field" "$unpacked/manifest.json")
        [ "$unpacked/${named#"$dirname"/}" = "$server" ] || fail "the manifest's $field is $named, which is not the server in the bundle"
    done
    [ -x "$server" ] || fail "$asset holds no executable at server/{{ APP }}/Contents/MacOS/mcp-cronometer"
    kind=$(file -b "$server")
    [ "$kind" = 'Mach-O 64-bit executable arm64' ] || fail "the server is '$kind', expected a Mach-O executable for arm64"
    bundled=$(plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist")
    [ "$bundled" = "$version" ] || fail "the bundle is version '$bundled', expected '$version'"
    just do apple-verify-signed "$app"
    # Captured, then searched from a here-string, never through a pipe: grep
    # -q closes a pipe at its match, and what writes into it is then killed
    # by SIGPIPE, which pipefail makes the pipeline's failure.
    details=$(codesign -d --verbose=2 "$app" 2>&1) || fail "codesign -d on {{ APP }}: $details"
    grep -q '^CodeDirectory .*flags=0x[0-9a-f]*(.*runtime.*)' <<< "$details" || fail "the bundle is not signed under the hardened runtime"
    if grep -q '^Authority=Developer ID Application' <<< "$details"; then
        just do apple-verify-notarized "$app"
    fi
    reported=$("$server" --version)
    [ "$reported" = "$version" ] || fail "the server reports version '$reported', expected '$version'"
    echo "verify-assets: $asset holds mcp-cronometer $version for arm64, signed"
