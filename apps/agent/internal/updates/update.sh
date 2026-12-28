# Argomenti: cosa fare (check o install), cartella dello stato, log.
# L'output finisce nel log; alla fine il codice di uscita va in "exit".
dir=$2 log=$3 status=0

refresh() {
  echo "==> leggo gli elenchi dei pacchetti"
  apt-get -o APT::Update::Error-Mode=any update && touch "$dir/checked"
}

# --with-new-pkgs: come "apt upgrade", aggiunge i pacchetti nuovi (un kernel è
# sempre un pacchetto nuovo) ma non ne toglie mai. Le configurazioni modificate
# a mano restano come sono.
upgrade() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold \
    -y --with-new-pkgs upgrade
}

if [ "$1" = check ]; then
  refresh || status=$?
else
  refresh || echo "alcuni elenchi non sono aggiornati: proseguo con quelli presenti"
  echo
  echo "==> installo gli aggiornamenti"
  upgrade || status=$?
  if [ "$status" != 0 ] && grep -q 'dpkg --configure -a' "$log"; then
    echo
    echo "==> completo un'installazione interrotta e riprovo"
    status=0
    { dpkg --force-confdef --force-confold --configure -a && upgrade; } || status=$?
  fi
fi

echo "$status" >"$dir/exit.tmp" && mv "$dir/exit.tmp" "$dir/exit"
