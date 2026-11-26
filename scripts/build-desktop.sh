#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
(cd apps/desktop && pnpm install --frozen-lockfile && pnpm build)
mkdir -p dist/Tiimi-Preview.app/Contents/MacOS dist/Tiimi-Preview.app/Contents/Resources
go build -trimpath -o dist/Tiimi-Preview.app/Contents/MacOS/tk-service .
(cd cmd/tiimi && MACOSX_DEPLOYMENT_TARGET=13.0 CGO_LDFLAGS="-mmacosx-version-min=13.0" go build -trimpath -o ../../dist/Tiimi-Preview.app/Contents/MacOS/Tiimi .)
cp apps/desktop/Info.plist dist/Tiimi-Preview.app/Contents/Info.plist
codesign --force --deep --sign - dist/Tiimi-Preview.app
printf 'Built local ad-hoc signed preview: %s/dist/Tiimi-Preview.app\n' "$PWD"
