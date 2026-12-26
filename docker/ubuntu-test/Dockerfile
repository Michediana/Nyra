# Ambiente di test per l'App Store su Ubuntu Server: systemd gira come PID 1
# perché l'agent usa systemctl e i pacchetti (mariadb, mysql, mongodb, …)
# avviano i loro servizi nel postinst — un container "normale" non lo permette.
FROM ubuntu:24.04

ENV DEBIAN_FRONTEND=noninteractive

RUN apt-get update && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus \
      curl ca-certificates gnupg git python3 build-essential \
    && rm -rf /var/lib/apt/lists/*

# Node LTS da NodeSource + pnpm, nella versione fissata in pnpm-lock.yaml: con
# una più nuova "pnpm install" si ferma e riscrive il lockfile
RUN curl -fsSL https://deb.nodesource.com/setup_24.x | bash - \
    && apt-get install -y nodejs \
    && npm install -g pnpm@11.18.0 \
    && rm -rf /var/lib/apt/lists/*

# Go per l'agent (stessa versione di apps/agent/go.mod)
COPY --from=golang:1.27.5 /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}"

# unit inutili (o dannose) dentro un container
RUN systemctl mask \
      systemd-udevd.service \
      systemd-udevd-kernel.socket \
      systemd-udevd-control.socket \
      systemd-modules-load.service \
      sys-kernel-config.mount \
      sys-kernel-debug.mount

# Comportati come un server vero: l'immagine ubuntu ha un policy-rc.d che
# impedisce ai postinst di avviare i servizi (su un server non esiste), e
# liste apt vuote (senza candidati nginx/redis risulterebbero indisponibili).
RUN rm -f /usr/sbin/policy-rc.d && apt-get update

WORKDIR /workspace

STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
