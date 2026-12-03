#!/bin/sh
# Builds the Pi release tarballs on a dev machine (needs Go and Node).
#   ./build.sh            -> out/xibo-pi-arm64.tar.gz, out/xibo-pi-armhf.tar.gz
#   NO_CORE=1 ./build.sh  -> same, without the core binary (browser bench test with tools/fake-core.py)
set -eu
cd "$(dirname "$0")"
CORE_DIR=${CORE_DIR:-../core}

(cd web && npm ci --silent && npm run build)
rm -rf out && mkdir -p out

for arch in arm64 armhf; do
  d=out/xibo-pi-$arch
  mkdir -p "$d"
  if [ -z "${NO_CORE:-}" ]; then
    case $arch in arm64) env="GOARCH=arm64" ;; armhf) env="GOARCH=arm GOARM=7" ;; esac
    (cd "$CORE_DIR" && env CGO_ENABLED=0 GOOS=linux $env go build -trimpath -ldflags='-s -w' \
      -o "$OLDPWD/$d/xibo-player" ./cmd/xibo-player)
  fi
  cp -r web/dist "$d/web"
  cp kiosk/xibo-kiosk kiosk/kiosk.env install.sh tools/fake-core.py "$d/"
  cp -r systemd "$d/"
  tar -C out -czf "out/xibo-pi-$arch.tar.gz" "xibo-pi-$arch"
done
ls -la out/*.tar.gz
