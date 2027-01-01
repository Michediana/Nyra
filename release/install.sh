#!/usr/bin/env bash
# Installa Nyra, o la aggiorna se c'è già:
#
#   curl -fsSL https://github.com/Michediana/Nyra/releases/latest/download/install.sh | sudo bash
#
# NYRA_RELEASE_URL cambia la cartella da cui scaricare; la firma si controlla lo stesso.
set -euo pipefail

url=${NYRA_RELEASE_URL:-https://github.com/Michediana/Nyra/releases/latest/download}
work= # globale: la usa anche la pulizia all'uscita

# la stessa di apps/agent/internal/selfupdate/release.pub
public_key() {
  cat <<'KEY'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA82eKka5i5mbd56RtqouF5z+Nm9TUHO0fl5fPRLefQwQ=
-----END PUBLIC KEY-----
KEY
}

fail() { echo "ERRORE: $*" >&2; exit 1; }
say() { echo "==> $*"; }
fetch() { curl -fsSL --retry 3 --connect-timeout 20 -o "$2" "$1" || fail "non riesco a scaricare $1"; }

supported() {
  local ID= VERSION_ID=
  [ -r /etc/os-release ] || return 1
  . /etc/os-release
  case $ID:${VERSION_ID} in
    ubuntu:22.04 | ubuntu:24.04 | ubuntu:26.04 | debian:12 | debian:13) ;;
    almalinux:9* | almalinux:10* | rhel:9* | rhel:10* | rocky:9* | rocky:10*) ;;
    *) return 1 ;;
  esac
}

tools() {
  local missing=
  command -v curl >/dev/null || missing="$missing curl"
  command -v openssl >/dev/null || missing="$missing openssl"
  command -v tar >/dev/null || missing="$missing tar"
  [ -n "$missing" ] || return 0
  say "installo$missing"
  # shellcheck disable=SC2086
  if command -v dnf >/dev/null; then
    dnf -y -q install $missing
  else
    apt-get -o DPkg::Lock::Timeout=300 -qq update
    DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -qq install -y --no-install-recommends ca-certificates $missing
  fi
}

main() {
  local arch name address port code
  [ "$(id -u)" = 0 ] || fail "serve root: aggiungi sudo prima di bash"
  [ -d /run/systemd/system ] || fail "Nyra ha bisogno di systemd"
  supported || fail "questo sistema non è supportato: vedi https://github.com/Michediana/Nyra#compatibilità-tra-sistemi-operativi"
  case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64; say "attenzione: su ARM64 Nyra non è ancora stata provata" ;;
    *) fail "processore non supportato: $(uname -m)" ;;
  esac
  if [ ! -e /opt/nyra ] && (exec 3<>/dev/tcp/127.0.0.1/4000) 2>/dev/null; then
    fail "la porta 4000, quella del pannello, è già usata da un altro programma"
  fi
  if [ ! -e /opt/nyra ] && [ -d /www/server/panel ]; then
    say "qui c'è aaPanel: Nyra può installarsi accanto, ma il suo web server vuole le porte 80 e 443 libere"
  fi
  tools

  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  say "scarico Nyra"
  fetch "$url/SHA256SUMS" "$work/SHA256SUMS"
  fetch "$url/SHA256SUMS.sig" "$work/SHA256SUMS.sig"
  public_key >"$work/key.pem"
  openssl pkeyutl -verify -pubin -inkey "$work/key.pem" -rawin -in "$work/SHA256SUMS" \
    -sigfile "$work/SHA256SUMS.sig" >/dev/null 2>&1 || fail "la firma non è valida: non installo niente"
  name=$(sed -nE "s/^[0-9a-f]{64}  (nyra-[0-9]+\.[0-9]+\.[0-9]+-linux-$arch\.tar\.gz)\$/\1/p" "$work/SHA256SUMS")
  [ "$(printf '%s\n' "$name" | grep -c .)" = 1 ] || fail "questa release non ha un pacchetto per $arch"
  fetch "$url/$name" "$work/$name"
  (cd "$work" && grep -F "  $name" SHA256SUMS | sha256sum -c --status) || fail "il pacchetto scaricato è rovinato"

  rm -rf /opt/nyra.new
  mkdir -p /opt/nyra.new
  tar --no-same-owner -C /opt/nyra.new -xzf "$work/$name"
  bash /opt/nyra.new/setup.sh

  address=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p') || true
  port=$(systemctl show -P Environment nyra-server | tr ' ' '\n' | sed -n 's/^PORT=//p' | tail -n 1)
  echo
  echo "Pannello:  https://${address:-INDIRIZZO-DEL-SERVER}:${port:-4000}"
  echo "           Il browser avvisa che il certificato non è riconosciuto: lo ha creato Nyra."
  echo "           Impronta SHA-256: $(openssl x509 -in /var/lib/nyra/panel.pem -noout -fingerprint -sha256 | cut -d= -f2)"
  code=$(cat /var/lib/nyra/setup-code 2>/dev/null) || true
  if [ -n "$code" ]; then
    echo "Codice di primo accesso:  $code"
    echo "Se il server ha un firewall del provider, apri anche lì la porta ${port:-4000}."
  fi
}

# tutto in una funzione: uno scaricamento interrotto non esegue uno script a metà
main "$@"; exit
