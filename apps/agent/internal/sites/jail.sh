#!/bin/sh
# Creato da Nyra: viene riscritto dal pannello.
#
#   jail.sh up|down <gabbia> <utente> <dominio> <cartella del sito> <home> <strumenti> <cartella di Nyra>
#
# Prepara la cartella in cui sshd chiude l'utente di un sito. Sta tutta in
# memoria (pochi KB) e si smonta in un colpo solo: sul disco non resta niente e
# non si rischia di cancellare i file del sito passando da qui.
set -eu
action=$1 jail=$2 user=$3 domain=$4 site=$5 home=$6 tools=$7 nyra=$8

clean() {
    while mountpoint -q "$jail"; do umount -R -l "$jail"; done
}

if [ "$action" = down ]; then
    clean
    [ ! -d "$jail" ] || rmdir "$jail"
    exit 0
fi

# monta $1 nello stesso punto della gabbia, o in $2
readonly_bind() {
    mkdir -p "$jail${2:-$1}"
    mount --bind "$1" "$jail${2:-$1}"
    mount -o remount,bind,ro,nosuid,nodev "$jail${2:-$1}"
}
writable_bind() {
    mkdir -p "$jail$1"
    mount --bind "$1" "$jail$1"
    mount -o remount,bind,nosuid,nodev "$jail$1"
}

mkdir -p "$jail"
clean
trap 'clean' EXIT
mount -t tmpfs -o mode=0755,size=4m,nosuid,nodev nyra-jail "$jail"

# programmi e librerie; nosuid toglie i permessi speciali a sudo, su e simili
readonly_bind /usr
for dir in bin sbin lib lib32 lib64 libx32; do
    if [ -L "/$dir" ]; then
        cp -P "/$dir" "$jail/$dir"
    elif [ -d "/$dir" ]; then
        readonly_bind "/$dir"
    fi
done
readonly_bind "$nyra/server"
readonly_bind "$nyra/data/node"
readonly_bind "$tools" "$nyra/cli"

# le uniche cartelle scrivibili
writable_bind "$site"
writable_bind "$home"
ln -s "$home" "$jail/nonexistent" # la home indicata in /etc/passwd del server
ln -s "$home/tmp" "$jail/tmp"
mkdir "$jail/var"
ln -s "$home/tmp" "$jail/var/tmp"

# /etc: solo ciò che serve ai programmi, niente del server
etc=$jail/etc
mkdir -p "$etc" "$etc/ssl" "$etc/pki/tls" # pki è la cartella dei certificati di RHEL
uid=$(id -u "$user") gid=$(id -g "$user")
printf 'root:x:0:0:root:/nonexistent:/usr/sbin/nologin\n%s:x:%s:%s:%s:%s:/bin/bash\n' \
    "$user" "$uid" "$gid" "$domain" "$home" >"$etc/passwd"
printf 'root:x:0:\n%s:x:%s:\n' "$user" "$gid" >"$etc/group"
printf 'passwd: files\ngroup: files\nhosts: files dns\n' >"$etc/nsswitch.conf"
for file in hosts resolv.conf localtime ld.so.cache services protocols mime.types inputrc ssl/openssl.cnf \
    pki/tls/openssl.cnf pki/tls/cert.pem; do
    [ ! -e "/etc/$file" ] || cp -L "/etc/$file" "$etc/$file"
done
for dir in alternatives ssl/certs crypto-policies pki/ca-trust pki/tls/certs; do
    [ ! -d "/etc/$dir" ] || readonly_bind "/etc/$dir"
done

# Una sessione interattiva legge profile, un comando ("ssh utente@server php …"),
# sftp e rsync leggono bash.bashrc: in entrambi i casi si parte dal sito.
cat >"$etc/bash.bashrc" <<END
if [ -z "\${NYRA_SITE:-}" ]; then
    export NYRA_SITE='$domain' HOME='$home' TMPDIR='$home/tmp' LANG="\${LANG:-C.UTF-8}"
    export NPM_CONFIG_PREFIX="\$HOME/.local"
    export PATH="\$HOME/bin:\$HOME/.local/bin:$nyra/cli/bin:/usr/local/bin:/usr/bin:/bin"
    mkdir -p "\$HOME/bin"
    cd '$site'
fi
if [ -n "\${PS1:-}" ]; then
    PS1='$domain:\w\\\$ '
fi
END
cat >"$etc/profile" <<'END'
. /etc/bash.bashrc
[ ! -r ~/.bashrc ] || . ~/.bashrc
END
# La bash di RHEL non legge bash.bashrc, ma .bashrc nella home indicata dal server.
if ! grep -q /etc/bash.bashrc /bin/bash; then
    rm "$jail/nonexistent"
    mkdir "$jail/nonexistent"
    printf '. /etc/profile\n' >"$jail/nonexistent/.bashrc"
fi
chmod 0644 "$etc"/*.* "$etc/passwd" "$etc/group" "$etc/profile"

mkdir -p "$jail/dev/pts"
for device in null zero full random urandom tty ptmx; do
    : >"$jail/dev/$device"
    mount --bind "/dev/$device" "$jail/dev/$device"
done
mount --bind /dev/pts "$jail/dev/pts"
ln -s /proc/self/fd "$jail/dev/fd"
ln -s /proc/self/fd/0 "$jail/dev/stdin"
ln -s /proc/self/fd/1 "$jail/dev/stdout"
ln -s /proc/self/fd/2 "$jail/dev/stderr"
ln -s "$home/tmp" "$jail/dev/shm"

# hidepid nasconde i processi degli altri. Prima di Linux 5.8 cambierebbe anche
# /proc del server.
options=ro,nosuid,nodev,noexec
release=$(uname -r)
major=${release%%.*} minor=${release#*.}
minor=${minor%%[!0-9]*}
if [ "$major" -gt 5 ] || { [ "$major" -eq 5 ] && [ "$minor" -ge 8 ]; }; then
    options=$options,hidepid=2
fi
mkdir "$jail/proc"
mount -t proc -o "$options" proc "$jail/proc"

mount -o remount,ro,mode=0755,nosuid,nodev "$jail"
trap - EXIT
