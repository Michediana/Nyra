#!/usr/bin/env bash
# Compila Nyra e la avvia nel container di test come in produzione: agent root,
# server con l'utente `nyra`, entrambi servizi systemd. Va rilanciato dopo ogni
# modifica al codice; dati, siti e app installate restano.
#
#   bash docker/ubuntu-test/deploy.sh   → http://localhost:4000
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
tar -C apps/web/build/client -cf - . | remote tar --no-same-owner -C /opt/nyra.new/web -xf -

remote bash -euo pipefail <<'REMOTE'
getent group nyra >/dev/null || groupadd --system nyra
id nyra >/dev/null 2>&1 || useradd --system --gid nyra --home-dir /var/lib/nyra --shell /bin/bash nyra
chmod -R u=rwX,go=rX /opt/nyra.new
chmod 755 /opt/nyra.new/nyra-agent /opt/nyra.new/nyra-server
install -d -m 750 -o nyra -g nyra /var/lib/nyra
find /var/lib/nyra -maxdepth 1 -name 'nyra.db*' -exec chown nyra:nyra {} +

cat >/etc/systemd/system/nyra-agent.service <<'UNIT'
[Unit]
Description=Nyra agent
After=network.target

[Service]
User=root
Environment=NYRA_AGENT_SOCKET_PATH=/run/nyra/agent.sock
Environment=NYRA_AUDIT_LOG_PATH=/var/log/nyra/audit.log
RuntimeDirectory=nyra
ExecStart=/opt/nyra/nyra-agent
Restart=on-failure

[Install]
WantedBy=multi-user.target
UNIT

cat >/etc/systemd/system/nyra-server.service <<'UNIT'
[Unit]
Description=Nyra server
After=network.target nyra-agent.service
Wants=nyra-agent.service

[Service]
User=nyra
Group=nyra
WorkingDirectory=/var/lib/nyra
Environment=NYRA_AGENT_SOCKET_PATH=/run/nyra/agent.sock
Environment=NYRA_DB_PATH=/var/lib/nyra/nyra.db
Environment=NYRA_WEB_DIR=/opt/nyra/web
ExecStart=/opt/nyra/nyra-server
Restart=on-failure

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl stop nyra-server nyra-agent 2>/dev/null || true
rm -rf /opt/nyra
mv /opt/nyra.new /opt/nyra
# con SELinux systemd avvia solo i file con questa etichetta; il resto lo fa l'agent
[ ! -e /sys/fs/selinux/enforce ] || chcon -t bin_t /opt/nyra/nyra-agent /opt/nyra/nyra-server
systemctl enable --now --quiet nyra-agent nyra-server
for _ in $(seq 20); do
  if [ -S /run/nyra/agent.sock ] && curl -fsS -o /dev/null http://127.0.0.1:4000/api/setup/status; then
    exit 0
  fi
  sleep 0.5
done
journalctl -u nyra-agent -u nyra-server -n 30 --no-pager
exit 1
REMOTE
echo "Nyra è attiva sulla porta 4000 di ${NYRA_SSH:-$container}"
