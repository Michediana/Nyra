# Argomenti: cosa fare (check o install), cartella dello stato, log.
# L'output finisce nel log; alla fine il codice di uscita va in "exit".
dir=$2 status=0

refresh() {
  echo "==> leggo gli elenchi dei pacchetti"
  dnf -y --refresh makecache && touch "$dir/checked"
}

if [ "$1" = check ]; then
  refresh || status=$?
else
  refresh || echo "alcuni elenchi non sono aggiornati: proseguo con quelli presenti"
  echo
  echo "==> installo gli aggiornamenti"
  # come "apt upgrade" non toglie niente e lascia le configurazioni modificate
  before=$(rpm --query httpd-core 2>/dev/null)
  dnf -y upgrade || status=$?
  # gli Apache dei siti sono di Nyra: il pacchetto non sa di doverli riavviare
  if [ "$before" != "$(rpm --query httpd-core 2>/dev/null)" ]; then
    systemctl try-restart 'nyra-apache-*.service' || status=$?
  fi
fi

echo "$status" >"$dir/exit.tmp" && mv "$dir/exit.tmp" "$dir/exit"
