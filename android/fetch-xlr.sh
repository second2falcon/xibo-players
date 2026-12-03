#!/bin/sh
# Puts the XLR browser bundle into the app's web assets. Run before building.
set -e
VERSION=${XLR_VERSION:-1.0.38}
DIR=$(cd "$(dirname "$0")" && pwd)/app/src/main/assets/web/xlr
TMP=$(mktemp -d)
(cd "$TMP" && npm pack --silent "@xibosignage/xibo-layout-renderer@$VERSION" >/dev/null && tar xzf ./*.tgz)
mkdir -p "$DIR"
cp "$TMP/package/dist/xibo-layout-renderer.min.js" "$TMP/package/dist/styles.css" "$DIR/"
cp -r "$TMP/package/dist/assets" "$DIR/" 2>/dev/null || true
rm -rf "$TMP"
echo "XLR $VERSION -> $DIR"
