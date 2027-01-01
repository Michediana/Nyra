# Release

Una release è un tag `vX.Y.Z`. La compila e la pubblica GitHub (`.github/workflows/release.yml`):

```bash
git tag v0.1.0 && git push origin v0.1.0
```

Il lavoro `publish` aspetta la tua approvazione nella pagina Actions. Usa numeri sempre crescenti: i server installano solo versioni più recenti della loro.

## Contenuto

- `nyra-X.Y.Z-linux-ARCH.tar.gz`: agent, server, webapp, servizi systemd, il comando `nyra` e `setup.sh`.
- `install.sh`: installa o aggiorna, controllando firma e hash.
- `SHA256SUMS` e `SHA256SUMS.sig`: gli hash e la loro firma Ed25519. La versione sta nel nome del pacchetto, quindi è firmata anche lei.

`setup.sh` salva database e versione in uso, mette la nuova e, se entro un minuto non risponde, torna indietro. Lo usano `install.sh`, l'aggiornamento dal pannello (`apps/agent/internal/selfupdate`) e `docker/ubuntu-test/deploy.sh`.

## Chiave di firma

L'agent gira come root e installa tutto ciò che è firmato con questa chiave: chi la ottiene, insieme all'accesso alla repository, controlla tutti i server.

- La parte privata va nel segreto `NYRA_SIGNING_KEY` dell'ambiente `release` di GitHub, con approvazione obbligatoria, e in una copia fuori dal computer. Se si perde, i server installati non possono più aggiornarsi dal pannello.
- La parte pubblica è in `apps/agent/internal/selfupdate/release.pub` e in `install.sh`; un test controlla che siano uguali.
- Per cambiarla serve una release firmata con la vecchia che contenga la nuova.

## Prova in locale

```bash
bash release/build.sh 0.1.0 amd64
openssl pkeyutl -sign -rawin -inkey CHIAVE -in dist/release/SHA256SUMS -out dist/release/SHA256SUMS.sig
```

Poi si serve `dist/release` via HTTP e si passa l'indirizzo in `NYRA_RELEASE_URL`, a `install.sh` o al servizio `nyra-agent`.
