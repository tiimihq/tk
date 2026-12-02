#!/bin/sh
# Builds a Tiimi desktop release that can update itself (B050): the app, its zip, and the signed update manifest for
# its channel. Nothing is uploaded; publishing the two files is a separate, deliberate step.
#
# Required:
#   VERSION=1.2.3            release number, no "v"
#   FEED=https://…/stable.json  where this channel's manifest will be published (stamped into the app)
#   UPDATE_KEY_FILE=…        the Ed25519 private key (chmod 600, kept outside the repository; see tiimi-release keygen)
# Optional:
#   CHANNEL=preview|stable   default preview; each channel has its own bundle identifier and feed
#   SIGN_IDENTITY="Developer ID Application: … (TEAMID)" and TEAM_ID=TEAMID   without them the app is ad-hoc signed,
#                            which runs only on the Mac that built it and is for testing
#   NOTARY_PROFILE=…         an xcrun notarytool keychain profile; notarizes and staples when set
#   ARCH=universal|native    default universal (Apple silicon and Intel)
#   ARTIFACT_URL=…           where the zip will be served; default: next to the manifest
#   NOTES=file               release notes shown in the Updates screen
#   OUT=dist/release         output folder
#   TAGS=p0test UPDATE_SMOKE_BASE=/tmp/…   test builds only (scripts/update-smoke.py)
set -eu
cd "$(dirname "$0")/.."
root=$PWD

: "${VERSION:?set VERSION, e.g. VERSION=1.2.3}"
: "${FEED:?set FEED to the channel manifest URL}"
: "${UPDATE_KEY_FILE:?set UPDATE_KEY_FILE to the update signing key}"
CHANNEL=${CHANNEL:-preview}
ARCH=${ARCH:-universal}
OUT=${OUT:-dist/release}
TAGS=${TAGS:-}
UPDATE_SMOKE_BASE=${UPDATE_SMOKE_BASE:-}
SIGN_IDENTITY=${SIGN_IDENTITY:-}
TEAM_ID=${TEAM_ID:-}
NOTARY_PROFILE=${NOTARY_PROFILE:-}

case "$VERSION" in v*|dev|"") echo "VERSION must be a release number like 1.2.3" >&2; exit 1;; esac
case "$CHANNEL" in
  stable) bundle_id=dev.tiimi.app; name="Tiimi";;
  preview) bundle_id=dev.tiimi.preview; name="Tiimi Preview";;
  *) echo "CHANNEL must be stable or preview" >&2; exit 1;;
esac
url_scheme=yes
if [ -n "$UPDATE_SMOKE_BASE" ]; then
  # The smoke's builds must never be mistaken for, or replace, a real install: their own identity, no tiimi:// links.
  [ "$TAGS" = p0test ] || { echo "UPDATE_SMOKE_BASE needs TAGS=p0test" >&2; exit 1; }
  bundle_id=dev.tiimi.smoke; name="Tiimi Update Smoke"; url_scheme=no
else
  case "$FEED" in https://*) ;; *) echo "FEED must be https" >&2; exit 1;; esac
fi
if [ -n "$SIGN_IDENTITY" ] && [ -z "$TEAM_ID" ]; then echo "SIGN_IDENTITY needs TEAM_ID (the app checks updates against it)" >&2; exit 1; fi
if [ -z "$SIGN_IDENTITY" ] && [ -n "$TEAM_ID" ]; then echo "TEAM_ID without SIGN_IDENTITY would make the app refuse its own updates" >&2; exit 1; fi
if [ -n "$NOTARY_PROFILE" ] && [ -z "$SIGN_IDENTITY" ]; then echo "notarizing needs SIGN_IDENTITY" >&2; exit 1; fi

work=$(mktemp -d "${TMPDIR:-/tmp}/tiimi-release.XXXXXX")
trap 'rm -rf "$work"' EXIT
release_tool="$work/tiimi-release"
go build -o "$release_tool" ./cmd/tiimi-release
public_key=$("$release_tool" public "$UPDATE_KEY_FILE")

if [ "${SKIP_FRONTEND:-}" != 1 ]; then
  (cd apps/desktop && pnpm install --frozen-lockfile && pnpm build)
fi

case "$ARCH" in
  universal) arches="arm64 amd64";;
  native) arches=$(go env GOARCH);;
  *) echo "ARCH must be universal or native" >&2; exit 1;;
esac
stamp="-X main.version=$VERSION -X main.channel=$CHANNEL -X main.feed=$FEED -X main.updateKey=$public_key -X main.teamID=$TEAM_ID -X main.bundleID=$bundle_id -X 'main.appName=$name'"
[ -n "$UPDATE_SMOKE_BASE" ] && stamp="$stamp -X main.updateSmokeBase=$UPDATE_SMOKE_BASE"
for a in $arches; do
  clang_arch=$a; [ "$a" = amd64 ] && clang_arch=x86_64
  CGO_ENABLED=0 GOOS=darwin GOARCH=$a go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$work/tk-service-$a" .
  (cd cmd/tiimi && CGO_ENABLED=1 GOOS=darwin GOARCH=$a CC="clang -arch $clang_arch" MACOSX_DEPLOYMENT_TARGET=13.0 CGO_LDFLAGS="-mmacosx-version-min=13.0" \
    go build -trimpath -tags "$TAGS" -ldflags "-s -w $stamp" -o "$work/Tiimi-$a" .)
done

app="$work/$name.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
for bin in Tiimi tk-service; do
  set --
  for a in $arches; do set -- "$@" "$work/$bin-$a"; done
  lipo -create "$@" -output "$app/Contents/MacOS/$bin"
done
urls=""
[ "$url_scheme" = yes ] && urls="<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLName</key><string>$bundle_id</string><key>CFBundleURLSchemes</key><array><string>tiimi</string></array></dict></array>"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>$name</string><key>CFBundleDisplayName</key><string>$name</string>
<key>CFBundleIdentifier</key><string>$bundle_id</string><key>CFBundleExecutable</key><string>Tiimi</string>
<key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>$VERSION</string>
<key>CFBundleVersion</key><string>$VERSION</string><key>NSHighResolutionCapable</key><true/>
<key>LSMinimumSystemVersion</key><string>13.0</string>$urls
</dict></plist>
PLIST
plutil -lint "$app/Contents/Info.plist" >/dev/null

if [ -n "$SIGN_IDENTITY" ]; then
  # Inside out, with the hardened runtime and a secure timestamp, as notarization requires.
  codesign --force --options runtime --timestamp --sign "$SIGN_IDENTITY" "$app/Contents/MacOS/tk-service"
  codesign --force --options runtime --timestamp --sign "$SIGN_IDENTITY" "$app"
else
  codesign --force --deep --sign - "$app"
fi
codesign --verify --deep --strict "$app"

if [ -n "$NOTARY_PROFILE" ]; then
  ditto -c -k --norsrc --noextattr --noqtn --keepParent "$app" "$work/notarize.zip"
  xcrun notarytool submit "$work/notarize.zip" --keychain-profile "$NOTARY_PROFILE" --wait
  xcrun stapler staple "$app"
  spctl --assess --type execute --verbose "$app"
fi

"$release_tool" check -app "$app" -bundle-id "$bundle_id" -version "$VERSION" -team "$TEAM_ID"

mkdir -p "$OUT"
zip="$OUT/Tiimi-$CHANNEL-$VERSION.zip"
rm -f "$zip"
# No extended attributes or resource forks: the updater unpacks "._" metadata entries as ordinary files, which breaks
# the signature's seal.
ditto -c -k --norsrc --noextattr --noqtn --keepParent "$app" "$zip"
if zipinfo -1 "$zip" | grep -Eq '(^|/)(\._|__MACOSX)'; then echo "the archive carries metadata files" >&2; exit 1; fi
arch_field=""; [ "$ARCH" = native ] && arch_field=$(go env GOARCH)
set -- -version "$VERSION" -channel "$CHANNEL" -archive "$zip" -key "$UPDATE_KEY_FILE" -arch "$arch_field" -name "$name $VERSION" -out "$OUT/$CHANNEL.json"
[ -n "${ARTIFACT_URL:-}" ] && set -- "$@" -url "$ARTIFACT_URL"
[ -n "${NOTES:-}" ] && set -- "$@" -notes "$NOTES"
"$release_tool" sign "$@"
if [ -z "$SIGN_IDENTITY" ]; then
  echo "note: ad-hoc signed. It runs only on this Mac; a public release needs SIGN_IDENTITY, TEAM_ID and NOTARY_PROFILE." >&2
fi
printf 'Built %s %s (%s): %s and %s\n' "$name" "$VERSION" "$CHANNEL" "$root/$zip" "$root/$OUT/$CHANNEL.json"
