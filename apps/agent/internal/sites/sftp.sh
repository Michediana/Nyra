#!/bin/sh
# Creato da Nyra: viene riscritto dal pannello.
#
#   sftp.sh up|down <gabbia> [<cartella del sito> [<sottocartella>]]
#
# Mostra una cartella del sito in <gabbia>/www. La gabbia deve essere di root,
# altrimenti sshd la rifiuta: per questo la cartella sta un livello più in basso.
set -eu
umask 022
action=$1 jail=$2 site=${3:-} folder=${4:-}

clean() {
    while mountpoint -q "$jail/www"; do umount -l "$jail/www"; done
}

if [ "$action" = down ]; then
    clean
    # rmdir e mai rm: se qualcosa fosse ancora montato si perderebbero i file del sito
    [ ! -d "$jail/www" ] || rmdir "$jail/www"
    [ ! -d "$jail" ] || rmdir "$jail"
    exit 0
fi

mkdir -p "$jail/www"
clean
trap 'clean' EXIT
cd -P "$site"
if [ -n "$folder" ]; then
    # il sito può cambiare le sue cartelle, anche in un symlink verso il server:
    # si controlla dove si è arrivati e si monta quella, non il percorso
    base=$(/bin/pwd -P)
    cd -P "$base/$folder"
    if [ "$(/bin/pwd -P)" != "$base/$folder" ]; then
        echo "$folder è un collegamento: serve una cartella vera" >&2
        exit 1
    fi
fi
mount --no-canonicalize --bind . "$jail/www"
mount -o remount,bind,nosuid,nodev,noexec "$jail/www"
trap - EXIT
