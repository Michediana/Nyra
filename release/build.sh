#!/usr/bin/env bash
# build.sh VERSIONE [amd64 arm64]: prepara i file di una release in dist/release.
# La firma è un passo a parte: vedi release/README.md.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?"uso: build.sh 0.1.0 [amd64 arm64]"}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "versione non valida: $version" >&2; exit 1; }
shift
[ $# -gt 0 ] || set -- amd64 arm64
out=$PWD/dist/release
rm -rf "$out"
mkdir -p "$out"

npm run build -w @nyra/web >"$out/web.log" 2>&1 || { cat "$out/web.log"; exit 1; }
rm "$out/web.log"
for arch in "$@"; do
  root=$out/$arch
  mkdir -p "$root/web"
  for app in agent server; do
    (cd "apps/$app" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath \
      -ldflags "-s -w -X nyra/agent/internal/selfupdate.Version=$version" -o "$root/nyra-$app" .)
  done
  cp -R apps/web/build/client/. "$root/web/"
  cp release/nyra release/setup.sh release/nyra-agent.service release/nyra-server.service LICENSE "$root/"
  tar --owner=0 --group=0 -C "$root" -czf "$out/nyra-$version-linux-$arch.tar.gz" .
  rm -rf "$root"
done
cp release/install.sh "$out/"
(cd "$out" && sha256sum --text -- * >SHA256SUMS.tmp && mv SHA256SUMS.tmp SHA256SUMS && sed -i 's/ \*/  /' SHA256SUMS && cat SHA256SUMS)
