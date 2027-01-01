#!/usr/bin/env bash
# Mette in uso la versione di Nyra già estratta e verificata in /opt/nyra.new.
# Se quella nuova non parte torna alla precedente, database compreso. Lo usano
# install.sh, l'aggiornamento dal pannello e docker/ubuntu-test/deploy.sh.
set -euo pipefail

new=/opt/nyra.new now=/opt/nyra old=/opt/nyra.previous
data=/var/lib/nyra saved=/var/lib/nyra-before-update
units=/etc/systemd/system
command=/usr/bin/nyra # /usr/local/bin non è nel percorso di sudo su RHEL

say() { echo "==> $*"; }

start() {
  systemctl daemon-reload
  systemctl reset-failed nyra-agent nyra-server 2>/dev/null || true
  systemctl enable --quiet nyra-agent nyra-server
  systemctl start nyra-agent nyra-server
}

stop() { systemctl stop nyra-server nyra-agent 2>/dev/null || true; }

setting() { systemctl show -P Environment nyra-server | tr ' ' '\n' | sed -n "s/^$1=//p" | tail -n 1; }

answers() {
  local host port
  host=$(setting NYRA_HOST) port=$(setting PORT)
  case $host in '' | 0.0.0.0 | ::) host=127.0.0.1 ;; *:*) host="[$host]" ;; esac
  # la versione precedente potrebbe conoscere solo HTTP
  curl -kfsS -m 5 -o /dev/null "https://$host:${port:-4000}/health" 2>/dev/null ||
    curl -fsS -m 5 -o /dev/null "http://$host:${port:-4000}/health" 2>/dev/null
}

# healthy: risponde entro un minuto, e dopo qualche secondo sono ancora gli stessi processi
healthy() {
  local deadline=$((SECONDS + 60)) pids
  while [ $SECONDS -lt $deadline ]; do
    if [ -S /run/nyra/agent.sock ] && answers; then
      pids=$(systemctl show -P MainPID nyra-agent nyra-server)
      sleep 4
      if [ "$pids" = "$(systemctl show -P MainPID nyra-agent nyra-server)" ] &&
        systemctl is-active --quiet nyra-agent && systemctl is-active --quiet nyra-server && answers; then
        return 0
      fi
    fi
    # systemd ha smesso di riprovare: inutile aspettare
    if systemctl is-failed --quiet nyra-agent || systemctl is-failed --quiet nyra-server; then return 1; fi
    sleep 1
  done
  return 1
}

logs() { journalctl -u nyra-agent -u nyra-server -n 30 --no-pager 2>/dev/null || true; }

go_back() {
  stop
  rm -rf "$now"
  mv "$old" "$now"
  cp "$saved"/units/* "$units/"
  [ -e "$now/nyra" ] || rm -f "$command" # prima della 0.1.2 non c'era
  # una migrazione potrebbe aver cambiato il database
  rm -f "$data"/nyra.db*
  cp -p "$saved"/db/nyra.db* "$data/" 2>/dev/null || true
  start
}

main() {
  local upgrade=
  [ "$(id -u)" = 0 ] || { echo "serve root" >&2; exit 1; }
  for file in nyra nyra-agent nyra-server web/index.html nyra-agent.service nyra-server.service; do
    [ -e "$new/$file" ] || { echo "manca $new/$file" >&2; exit 1; }
  done
  # uno alla volta
  exec 9>/run/nyra-setup.lock
  flock -n 9 || { echo "un'altra installazione di Nyra è in corso" >&2; exit 1; }

  getent group nyra >/dev/null || groupadd --system nyra
  id nyra >/dev/null 2>&1 || useradd --system --gid nyra --home-dir "$data" --shell /bin/bash nyra
  chown -R root:root "$new"
  chmod -R u=rwX,go=rX "$new"
  chmod 755 "$new/nyra" "$new/nyra-agent" "$new/nyra-server"
  # con SELinux systemd avvia solo i file con questa etichetta; il resto lo fa l'agent
  [ ! -e /sys/fs/selinux/enforce ] || chcon -t bin_t "$new/nyra-agent" "$new/nyra-server"
  # prima di fermare qualcosa: il programma è per questa macchina?
  "$new/nyra-agent" version >/dev/null || { echo "questa versione non funziona su questa macchina" >&2; exit 1; }
  install -d -m 750 -o nyra -g nyra "$data"

  if [ -x "$now/nyra-agent" ] && [ -e "$units/nyra-server.service" ]; then upgrade=1; fi
  say "installo Nyra $("$new/nyra-agent" version)"
  stop
  if [ -n "$upgrade" ]; then
    rm -rf "$saved"
    install -d -m 700 "$saved" "$saved/db" "$saved/units"
    cp "$units/nyra-agent.service" "$units/nyra-server.service" "$saved/units/"
    cp -p "$data"/nyra.db* "$saved/db/" 2>/dev/null || true
    rm -rf "$old"
    mv "$now" "$old"
  else
    rm -rf "$now"
  fi
  mv "$new" "$now"
  cp "$now/nyra-agent.service" "$now/nyra-server.service" "$units/"
  chmod 644 "$units/nyra-agent.service" "$units/nyra-server.service"
  find "$data" -maxdepth 1 -name 'nyra.db*' -exec chown nyra:nyra {} +
  if [ -L "$command" ] || [ ! -e "$command" ]; then
    ln -sfn "$now/nyra" "$command"
  else
    say "attenzione: $command è di un altro programma, per i comandi di Nyra usa $now/nyra"
  fi
  # solo alla prima installazione: cambiarlo dopo chiuderebbe fuori chi usa quello vecchio
  [ -n "$upgrade" ] || "$now/nyra" init-address
  say "avvio i servizi"
  if start && healthy; then
    say "Nyra è in funzione"
    return 0
  fi
  logs
  if [ -z "$upgrade" ]; then
    echo "Nyra non è partita: il motivo è qui sopra" >&2
    exit 1
  fi
  say "la versione nuova non funziona: torno a quella di prima"
  if go_back && healthy; then
    echo "aggiornamento annullato: è di nuovo in uso la versione di prima" >&2
  else
    logs
    echo "anche la versione di prima non riparte: il database salvato è in $saved" >&2
  fi
  exit 1
}

# tutto in una funzione: il file si sposta mentre viene eseguito
main "$@"; exit
