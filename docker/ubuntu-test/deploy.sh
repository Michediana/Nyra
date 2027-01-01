#!/usr/bin/env bash
# Compila Nyra e la avvia nel container di test come in produzione: agent root,
# server con l'utente `nyra`, entrambi servizi systemd. Va rilanciato dopo ogni
# modifica al codice; dati, siti e app installate restano.
#
#   bash docker/ubuntu-test/deploy.sh   → https://localhost:4000
#
# Per una macchina virtuale, con un utente che usa sudo senza password:
#
#   NYRA_SSH="-p 2222 utente@127.0.0.1" bash docker/ubuntu-test/deploy.sh
#
# Da Windows va lanciato con Git Bash. Serve Go, Node e il container già creato.
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
container=${NYRA_CONTAINER:-nyra-ubuntu-test}

remote() {
  if [ -n "${NYRA_SSH:-}" ]; then
    # shellcheck disable=SC2086,SC2029 — opzioni separate, comando citato da printf
    ssh -o BatchMode=yes $NYRA_SSH "sudo $(printf '%q ' "$@")"
  else
    docker exec -i "$container" "$@"
  fi
}

[ -n "${NYRA_SSH:-}" ] || docker start "$container" >/dev/null
case $(remote uname -m </dev/null | tr -d '\r') in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo "architettura non supportata" >&2; exit 1 ;;
esac
out=apps/agent/dist/deploy # ignorata da git
mkdir -p "$out"

build() {
  (cd "apps/$1" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w" -o "../../$out/nyra-$1" .)
}
build agent & agent=$!
build server & server=$!
npm run build -w @nyra/web >"$out/web.log" 2>&1 & web=$!
wait "$agent"
wait "$server"
wait "$web" || { cat "$out/web.log"; exit 1; }

remote sh -c 'rm -rf /opt/nyra.new && mkdir -p /opt/nyra.new/web' </dev/null
tar -C "$out" -cf - nyra-agent nyra-server | remote tar --no-same-owner -C /opt/nyra.new -xf -
tar -C release -cf - setup.sh nyra-agent.service nyra-server.service | remote tar --no-same-owner -C /opt/nyra.new -xf -
tar -C apps/web/build/client -cf - . | remote tar --no-same-owner -C /opt/nyra.new/web -xf -

remote bash /opt/nyra.new/setup.sh </dev/null
remote cat /var/lib/nyra/setup-code </dev/null 2>/dev/null | sed 's/^/Codice di primo accesso: /' || true
echo "Nyra è attiva sulla porta 4000 di ${NYRA_SSH:-$container}"
