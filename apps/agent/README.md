# Agent in Go

Processo privilegiato, unico componente di Nyra autorizzato a toccare il sistema operativo. Riceve le operazioni dal server tramite socket locale.

`npm run dev` lo avvia insieme a server e web (serve Go 1.27.5 o successivo).

## Stato

Disponibili: servizi, file manager, siti, Docker, pacchetti, database e firewall. `user.create` è dichiarata nel protocollo ma risponde `not implemented`.

## Ruoli

Ogni operazione ha un ruolo minimo, indicato in `handlers` (`internal/agent/agent.go`). L'agent lo verifica anche se lo ha già fatto il server, ma si fida del ruolo dichiarato: chi compromette il server può dichiararsi admin.

## Permessi del file manager

| Ruolo | Cosa può usare |
|---|---|
| admin | tutto sotto `NYRA_FS_ROOT` (predefinito `/`, `C:\` su Windows) e i volumi Docker |
| operator, viewer | solo `NYRA_WWW_ROOT` (predefinito `/nyra/www` su Linux, `~/.nyra/www` altrove), niente volumi |

- Il limite passa da `os.Root`, che rifiuta anche i symlink diretti fuori dalla cartella.
- Le cartelle superiori mostrano ai ruoli limitati solo il passo successivo, così da `/` si arriva a `/nyra/www`.
- I viewer possono solo elencare e leggere.
- I caricamenti (`fs.upload`) e i download (`fs.read`) vanno a blocchi, quindi non hanno limiti di dimensione. Il limite di 5 MB resta solo per l'editor (`fs.write`).
- Un file caricato si chiama `.nyra-upload-<id>` finché non è completo, poi sostituisce in un colpo solo quello con lo stesso nome, mantenendone permessi e proprietario. I resti di caricamenti abbandonati si eliminano dopo 24 ore, al primo caricamento a più blocchi nella stessa cartella.
- `fs.extract` estrae un archivio nella cartella in cui si trova, in background: zip, 7z, rar, tar (anche gz, bz2, xz, zst) e file singoli compressi. Il formato lo decide il contenuto. Prima di scrivere legge tutto l'archivio: percorsi che escono dalla cartella, password, spazio insufficiente e file già esistenti (senza `overwrite`) si scoprono senza toccare nulla. I collegamenti vengono saltati. Per tutti i ruoli vale il limite di `os.Root` sulla cartella di destinazione. I file prendono i permessi 644 (755 se eseguibili) e il proprietario del sito. Non sono supportati gli archivi divisi in più file.
- `fs.compress` crea uno zip o un tar.gz con alcune voci di una cartella. I symlink restano tali. Si ferma se restano meno di 200 MB liberi. Come `fs.extract`, non funziona nei volumi Docker.
- `fs.delete` con `recursive` elimina anche il contenuto delle cartelle, ma rifiuta quelle di primo livello, quelle da cui dipendono il sistema o Nyra e quelle dei siti (`internal/files/delete.go`).
- `fs.trash` sposta nel cestino, `/nyra/panel/trash` (solo root), con un rename: è immediato, ma vale solo per lo stesso disco e non per i volumi Docker. `fs.list` dice con `trash` se da quella cartella si può. Valgono le stesse cartelle protette di `fs.delete`.
- Il ripristino rimette l'elemento dov'era con permessi e proprietario di prima; se il sito è stato ricreato, passa al suo nuovo utente. Gli operator vedono solo ciò che era davvero nella cartella dei siti.
- Il cestino si svuota da solo dopo 30 giorni; la durata è in `/nyra/panel/trash.json` (0: mai).
- `fs.permissions` cambia permessi e proprietario, in background, anche ricorsivamente. Cartelle e file hanno permessi separati; setuid, setgid e sticky restano come sono. Il proprietario lo cambiano solo gli admin. Rifiuta le stesse cartelle protette di `fs.delete`; di un sito si può cambiare il contenuto ma non la cartella principale. I symlink non vengono seguiti.
- `fs.size` somma i file di una cartella senza uscire dal suo disco. Dopo 25 secondi risponde con quanto ha contato e `complete: false`.
- Nei volumi Docker ogni blocco avvia un container, quindi i caricamenti grandi sono più lenti. Con un reverse proxy davanti al pannello, le richieste devono poter arrivare ad almeno 4 MB (`client_max_body_size` in nginx).

## Siti

- I percorsi dei certificati manuali devono essere assoluti e senza spazi o caratteri speciali, perché finiscono in `nginx.conf`.
- Con Let's Encrypt i percorsi indicati dal client vengono ignorati: li decide l'agent.
- Le modifiche ai siti vengono eseguite una alla volta.
- Un sito può essere collegato a più database (`site.database.link`). In `site.json` restano solo istanza e nome: gli utenti si leggono dall'istanza e la password non viene conservata. Eliminare il sito (`site.delete`), o scollegarlo, non tocca i database.
- I file si eliminano solo con `deleteFiles`: la cartella viene spostata e cancellata in background, e se il server si riavvia si finisce alla partenza. I database li elimina il pannello, uno per volta e prima del sito: se uno fallisce il sito resta.
- Un certificato autofirmato (`ssl.mode` `selfsigned`, `internal/sites/selfsigned.go`) lo crea l'agent, senza openssl, e lo firma con la CA del server (`/nyra/panel/ca.pem`, 20 anni, leggibile solo da root): vale 825 giorni, copre tutti i domini del sito e sta con la chiave in `selfsigned.pem`, nella cartella di configurazione del sito. Si rifà quando si aggiunge un dominio o a 30 giorni dalla scadenza. Installando la CA su un dispositivo (`site.ca`, solo il certificato) spariscono gli avvisi per tutti i siti, anche dopo i rinnovi; se il file si perde ne nasce una nuova, da reinstallare. È pensato per i server raggiungibili solo in LAN.
- Ogni ora, e all'avvio, l'agent rinnova i certificati Let's Encrypt a cui resta meno di un terzo della durata e ricarica nginx se un certificato è cambiato, anche se l'ha rinnovato il timer di certbot o se uno manuale è stato sostituito. Dopo un errore riprova ogni 12 ore. I siti sospesi si rinnovano, se serve, appena li riattivi.
- Un sito sospeso non ha più il suo vhost: si fermano anche PHP, app, code e attività pianificate, mentre SSH, SFTP e database restano. Ai visitatori risponde `nyra_suspended.conf`, uno per tutti i siti sospesi, con un 503 e la pagina "Sito sospeso", anche in HTTPS se il certificato è leggibile.
- `site.logs` legge gli accessi e gli errori di nginx e il log di Apache, OpenLiteSpeed o FrankenPHP; `site.app.logs` quello dell'app Node.js.
- Un sito PHP o statico può esporre solo una sua sottocartella (`publicDir`, es. `public`), che può passare da un collegamento (`current/public`). Se manca viene creata solo insieme al sito. Il proprietario del sito può sempre cambiarla con un collegamento verso un altro: nginx segue solo quelli verso file dello stesso proprietario, contando dalla cartella del sito, e Apache gira con l'utente del sito. OpenLiteSpeed non controlla la cartella radice, quindi con lui non si può usare.
- Le regole di riscrittura (`rewrite`, in `rewrite.go`) valgono con il solo nginx e con FrankenPHP: gli altri leggono i `.htaccess`. Quelle di PrestaShop seguono la sua documentazione.
- I file e le cartelle che iniziano con un punto (`.env`, `.git`) non si aprono mai dal web, tranne `/.well-known`. I siti creati prima di questa regola la prendono al primo salvataggio o alla riattivazione.
- Nginx riceve sempre le richieste. Ogni sito statico o PHP sceglie se farsi servire da nginx stesso, da Apache o da OpenLiteSpeed (`engine`), che ascoltano solo su `127.0.0.1`. Un sito PHP può usare anche FrankenPHP.
- Apache e OpenLiteSpeed hanno un solo file con tutti i loro siti abilitati, `/nyra/etc/<app>/sites.conf`, riscritto e verificato a ogni modifica. Se non è valido torna quello di prima.
- OpenLiteSpeed legge i `.htaccess` solo all'avvio: dopo una modifica va riavviato.
- OpenLiteSpeed si ricarica avviando un processo nuovo e nel frattempo ignora altri reload: l'agent aspetta che sia pronto, circa un secondo a modifica. I siti attivi continuano a rispondere.
- Un sito Node.js è un'app che Nyra tiene accesa con un servizio suo, `nyra-site-<dominio>-<hash>`, e l'utente del sito. Serve l'nginx di Nyra. Il servizio c'è solo finché il sito è abilitato, e riparte da solo quando l'app si ferma.
- Il comando di avvio lo esegue `sh` nella cartella del sito. Con `node server.js` si risparmia la memoria di npm, che con `npm start` resta acceso.
- L'app riceve `PORT`, `HOST` e `NODE_ENV=production`. La porta la sceglie Nyra tra 20000 e 29999 e può cambiare a ogni riavvio. Può scrivere solo nella cartella del sito e in `/nyra/data/sites/<utente>`, che è la sua `HOME`.
- Un'app che ignora `HOST` risponde anche da fuori sulla sua porta, senza passare da nginx: il pannello avvisa ma non lo impedisce. Le porte su `127.0.0.1` sono raggiungibili anche dagli altri siti del server.
- Password e chiavi vanno tra le variabili della scheda App: il comando di avvio invece è leggibile da ogni utente del server. Va bene anche un file `.env` nella cartella del sito, che nginx non serve; lo legge l'app (`node --env-file=.env server.js`, dalla 20.6), non Nyra.
- Dopo aver cambiato i file l'app va riavviata dal pannello. Un'app che non parte dà solo un avviso. I log stanno nel journal di systemd.
- Nginx passa i WebSocket ai siti Node.js e ai reverse proxy; quelli già esistenti vanno salvati di nuovo.
- Un admin può aggiungere direttive sue al blocco nginx di un sito e al suo pool PHP (`site.config.write`). Stanno in `custom.conf` e `custom-php.conf`, nella cartella di configurazione del sito, e i salvataggi dal pannello non le toccano. Se la verifica non passa tornano quelle di prima. Nel pool non si possono cambiare utente e socket, da cui dipende l'isolamento.
- I limiti di PHP di un sito (`site.php.write`: memoria, durata, caricamenti, campi, processi, errori a schermo) stanno in `site.json`; quelli non indicati li decide il php.ini. In `other` ci sono le voci del catalogo di `stack.settings` con `perSite`, come sessioni e sicurezza: mancano quelle che valgono per forza per tutto il server, come OPcache. Le funzioni disattivate per un sito si aggiungono a quelle del php.ini, non le sostituiscono. Da lì vengono anche i limiti dei web server davanti a PHP: aspettano almeno 5 minuti, o quanto `max_execution_time` se è di più. Le direttive scritte a mano vincono.
- OpenLiteSpeed interrompe ogni richiesta dopo 30 secondi se `connTimeout` manca: Nyra lo aggiunge a `httpd_config.conf`, anche in quelli già creati, al primo salvataggio di un sito.
- OpenLiteSpeed usa sempre il PHP di LiteSpeed (LSPHP, app `lsphp`), mai PHP-FPM. Il pannello lo scarica al salvataggio del sito, se manca quella versione. Un sito creato quando usava PHP-FPM va salvato di nuovo: finché LSPHP non c'è, i salvataggi degli altri siti danno errore.
- Ogni sito ha il suo LSPHP (`sites/lsphp.go`), con l'utente del sito: systemd tiene aperto il socket `nyra-lsphp-<utente>.socket` e lo avvia alla prima richiesta. I processi inattivi escono dopo 30 secondi, il principale dopo un'ora.
- Il php.ini di quel sito è in `/nyra/etc/lsphp/sites/<utente>`: quello comune, più i limiti e le direttive del pannello, tradotte dal formato di PHP-FPM. `php_admin_value` diventa un valore normale, che il sito può cambiare con `ini_set`. LSPHP non legge i file `.user.ini`. Gli errori di PHP finiscono nel log di OpenLiteSpeed del sito.
- Quando cambia qualcosa, LSPHP riceve un socket nuovo, che prende il posto del vecchio in un colpo solo. I processi vecchi finiscono le richieste in corso (`KillMode=process`: OpenLiteSpeed rieseguirebbe da capo quelle interrotte), non ne ricevono altre ed escono. Con il solo riavvio del servizio continuerebbero a rispondere con le impostazioni di prima.
- OpenLiteSpeed non tiene aperte le connessioni a PHP (`persistConn 0`): una inattiva occupa un processo di PHP, e `maxConns` vale per ognuno dei suoi processi. Alcuni li terrebbero tutti e le altre richieste resterebbero in attesa.
- FrankenPHP (`sites/frankenphp.go`, app `frankenphp`) contiene il suo PHP e, come LSPHP, il pannello lo scarica al salvataggio. Ogni sito PHP che lo sceglie ha un suo server, `nyra-frankenphp-<utente>`, con l'utente del sito: systemd tiene aperto il socket e lo avvia alla prima richiesta. A differenza di LSPHP poi resta acceso.
- I file li serve nginx, che sceglie anche lo script come con PHP-FPM: valgono le regole di riscrittura e la protezione dei file nascosti, non i `.htaccess`. Indirizzo richiesto, IP del visitatore e HTTPS arrivano a PHP in intestazioni `X-Nyra-*`, che nginx sostituisce sempre.
- Con la modalità worker (`worker`: `laravel` o `symfony`) l'app resta in memoria. Finché manca il suo script il sito funziona in modalità classica e il pannello avvisa. Dopo aver cambiato i file va riavviata con `site.app.restart`; i deploy da Git lo fanno da sé.
- Durante un riavvio di FrankenPHP le richieste in corso hanno 10 secondi per finire e le nuove aspettano. Il log è nel journal. Le direttive PHP si scrivono nel formato di PHP-FPM, come per LSPHP: `pm.max_children` è il numero massimo di thread.
- La cache delle pagine di OpenLiteSpeed (LSCache) si accende sito per sito (`site.cache.write`, `sites/cache.go`) e salva solo le risposte per cui lo chiede l'applicazione, di solito con un plugin. Ogni sito ha la sua cartella in `/nyra/data/openlitespeed/cachedata`, tolta quando non serve più.
- Per le applicazioni senza plugin ci sono le regole (`site.cache.rules`, `sites/cacherules.go`): percorsi con una durata ed esclusioni. Valgono solo per le richieste GET senza cookie, a parte quelli innocui (statistiche e quelli indicati): chi ne ha uno sconosciuto passa sempre da PHP. Le risposte che impostano un cookie non si salvano.
- Le regole vincono su `Cache-Control: no-store` dell'applicazione, non su `X-LiteSpeed-Cache-Control: no-cache`. Cambiandole cambia la cartella, così le pagine salvate con le vecchie spariscono.
- Svuotarla (`site.cache.clear`) ricarica anche OpenLiteSpeed: i suoi processi tengono in memoria le pagine già lette e continuerebbero a servirle.
- OpenLiteSpeed salva una copia sola per HTTP e HTTPS. Un sito che risponde in entrambi non può quindi usare la cache: serve il redirect a HTTPS.
- Per tutti gli altri siti non statici la cache delle pagine la tiene nginx (`sites/nginxcache.go`), con le stesse regole. Le richieste ammesse passano a una location apposta; le altre non cambiano strada. Qui l'applicazione ha l'ultima parola: `Cache-Control: no-store`, `no-cache` o `private`, `Set-Cookie`, `Vary` e la durata che indica valgono sempre. Le richieste con intestazioni come `X-Forwarded-Host` non sono ammesse: un visitatore potrebbe far finire un indirizzo suo in una pagina che vedono tutti.
- Al massimo 256 MB per sito, in `/nyra/data/nginx/cachedata`, e meno se il disco è quasi pieno. `X-Nyra-Cache` nella risposta dice se la pagina viene dalla cache. Svuotarla non richiede il reload.
- Le statistiche della cache (`site.cache.stats`, `sites/cachestats.go`) contano le pagine dal log degli accessi, che nei siti con la cache di nginx ha in fondo anche l'esito e il motivo. Stanno nelle stesse righe di `stats.jsonl`.
- Dopo un deploy da Git riuscito la cache si svuota da sola, anche quella di OpenLiteSpeed.
- La cache del browser (`site.cache.browser`) usa `expires`: un anno per i file con la versione nell'indirizzo, un giorno per immagini e caratteri, un'ora per CSS e JavaScript. Se il sito indica una durata, vale la sua; per i siti Node.js e proxy decide sempre l'app.
- Il test vero è `TestNginxCache`, con `NYRA_TEST_NGINX`.
- Il modulo LiteSpeed Cache di PrestaShop (provato 1.6.2) conta su ESI, che OpenLiteSpeed non ha: un cliente riceve le pagine con il nome di un altro. Il pannello lo segnala.
- Il vecchio nginx di sistema (apt) funziona ancora, ma solo con il PHP di sistema e senza Apache o OpenLiteSpeed. Se c'è quello di Nyra, viene usato quello.
- Configurazione in `/nyra/panel/sites`, file in `/nyra/www`. Dove esiste già `/var/lib/nyra/sites` restano validi i percorsi di prima (`/var/lib/nyra/sites` e `/var/www`).

### App Node.js

La scheda App di un sito Node.js (`site.app.*`; `internal/sites/app.go`, `restart.go`, `appsettings.go`, `project.go`). Non c'è PM2: systemd fa già ripartire le app, e PM2 terrebbe acceso un processo Node.js in più.

- **Riavvio senza interruzioni**: un sito ha due servizi, `nyra-site-…` e `nyra-site-…-2`, e due porte, usati a turno. La copia nuova parte accanto a quella accesa; nginx passa a lei quando risponde, e la vecchia si spegne quando ha finito le richieste, al più tardi dopo 15 secondi (i WebSocket ancora aperti si chiudono). Vale per il pulsante, i deploy da Git, le impostazioni e gli aggiornamenti di Node.js.
- La copia nuova viene scartata se si ferma, se non risponde entro 5 minuti o se la pagina principale dà un errore 5xx che quella accesa non dà. Il sito resta su quella di prima, e il motivo compare nella scheda. Le impostazioni restano salvate: si riprova con Riavvia.
- Per qualche secondo le copie sono due: raddoppia la RAM e i lavori a orario possono partire due volte. Se la RAM libera non basta, o con "Riavvia senza interruzioni" spento, l'app si ferma e riparte, con una breve interruzione. Serve anche alle app che ignorano `PORT` e usano una porta fissa.
- **Variabili d'ambiente**: in `app-env.json`, leggibile solo da root, nella cartella del sito sotto `/nyra/panel/sites`; systemd le legge da `app-1.env` o `app-2.env`. Le vede solo un amministratore. Le ricevono anche gli script di deploy, tranne `NODE_ENV`. `PORT`, `HOST`, `HOSTNAME`, `HOME`, `TMPDIR` e `PATH` le decide Nyra.
- **Limite di memoria**: `MemoryMax`, senza swap. Se l'app lo supera viene chiusa e riparte solo lei.
- **Prepara e avvia** legge il `package.json`, propone i comandi, installa, compila e riavvia con l'utente del sito. Riconosce npm, pnpm e yarn. Usa `npm install` e non `npm ci`, che cancellerebbe `node_modules` mentre l'app lo usa.
- "Ferma" lascia attivo il sito, che risponde 502, e vale anche dopo un riavvio del server.

### Cron

La scheda Cron di un sito (`site.cron.*`, `internal/sites/cron.go`, `cronschedule.go`).

- L'orario è quello di un crontab, ma ogni attività è un timer e un servizio di systemd, con l'utente del sito e le protezioni degli altri servizi. Si vedono così esito, log e prossima esecuzione, e un'attività ancora in corso non parte due volte. Dopo 24 ore viene interrotta.
- I comandi possono contenere password: stanno in file leggibili solo da root, arrivano alla shell dallo standard input e il pannello li mostra solo agli admin.
- Con il sito spento le attività sono ferme. Al massimo 50 per sito; i siti proxy non ne hanno.
- Il test vero è `TestCronReal`, con `NYRA_TEST_CRON=1`.

### Statistiche

La scheda Statistiche (`site.stats.*`, `internal/sites/stats.go`, `statsprocs.go`).

- Il traffico viene dal log degli accessi di nginx, che per ogni sito ha un formato suo: quello "combined" con in fondo il tempo di risposta. Dopo un aggiornamento dell'agent le configurazioni vecchie si rigenerano all'avvio.
- CPU e RAM sono quelle dei processi dell'utente del sito, letti da `/proc`: il database non c'è, e un processo più breve di una lettura può sfuggire.
- I processi PHP contati sono quelli che stanno eseguendo una pagina, non quelli accesi in attesa: lo dice `/proc/<pid>/syscall`. I thread di FrankenPHP da fuori non si contano.
- Nell'elenco dei siti il tempo di risposta è la media delle sole pagine negli ultimi 5 minuti: immagini, CSS e simili la abbasserebbero. I WebSocket non hanno un tempo di risposta.
- Lo storico ha una riga ogni 5 minuti, per 30 giorni. Il dettaglio in tempo reale si raccoglie solo mentre qualcuno guarda; `site.stats.live`, chiesta ogni 2 secondi, e `site.stats.usage`, le medie per l'elenco dei siti, finiscono nell'audit log solo se falliscono.

## Docker

- I viewer non possono leggere i file compose.
- Eliminare un progetto toglie solo il file compose: i dati nella stessa cartella (es. `./data`) restano.
- I file compose vengono salvati con permessi `0600`, perché contengono spesso password.
- I log di un container mantengono l'ordine tra stdout e stderr, e sono limitati all'ultimo MiB.
- Scrivere un file compose equivale a essere root (può montare l'intero disco): solo gli admin possono farlo.

## Pacchetti e database

- Chiavi e script dei repository vengono scaricati in una cartella temporanea privata, non in percorsi fissi di `/tmp`.
- Se un'installazione fallisce, il file del repository aggiunto torna com'era: uno rotto bloccherebbe quelle successive.
- MongoDB: la chiave arriva da `pgp.mongodb.com` e la 7.0 non è disponibile su Ubuntu 24.04, per cui non viene pubblicata.
- Se Redis richiede una password, il pannello mostra l'errore restituito da `redis-cli`.
- Il catalogo (`internal/packages/catalog.json`) è generato da `catalog.ts`. Le ricette di installazione sono in `recipes.go` (apt) e `brew.go` (Homebrew): una nuova app va aggiunta anche lì.

## App sotto `/nyra`

Nginx, Apache, OpenLiteSpeed, PHP, LSPHP, FrankenPHP, MariaDB, MySQL, PostgreSQL, MongoDB, Redis e Node.js (`internal/stack`). Nyra scarica i `.deb` ufficiali e li **estrae** senza installarli, così più serie convivono:

| Percorso | Contenuto |
|---|---|
| `/nyra/server/<app>/<serie>/<versione>` | programma; il link `current` indica la versione attiva |
| `/nyra/data/<app>/<serie>` | dati |
| `/nyra/etc/<app>/<serie>` | configurazione e `instance.json` (versione, porta ed estensioni di PHP) |
| `/nyra/logs/<app>/<serie>` | log |

- I web server hanno una sola versione installata e nei percorsi non c'è la serie: `/nyra/server/nginx/<versione>`, `/nyra/etc/nginx`, servizio `nyra-nginx`.
- Con l'nginx di Nyra ogni sito ha un utente di sistema suo (`site-<dominio>-<hash>`), che resta anche dopo l'eliminazione del sito. PHP ha un pool per sito e Apache esegue ogni richiesta con l'utente del sito (`mpm-itk`, dal repository della distribuzione).
- Nginx e OpenLiteSpeed girano come `nyra-www`, che può leggere i file di tutti i siti ma non segue i symlink verso file di altri proprietari. Non eseguono codice dei siti.
- La protezione tra i siti è la cartella del sito, `0750`: chi la apre a tutti (`chmod 755` o `777`) rende i suoi file leggibili agli altri.
- Alla creazione del sito tutto ciò che è già nella sua cartella passa al suo utente. Poi il file manager assegna al sito ogni file che vi carica o crea.
- Sessioni e file temporanei di PHP stanno in `/nyra/data/sites/<utente>`; le verifiche di Let's Encrypt in `/nyra/panel/acme`.
- Le estensioni di PHP, LSPHP e FrankenPHP oltre a quelle incluse si scelgono dal pannello (`stack.extensions`, `stack/extensions.go`) tra quelle già compilate nel repository da cui arriva PHP. Valgono per una serie, quindi per tutti i siti che la usano; la scelta è in `instance.json` e resta con gli aggiornamenti.
- Cambiarle ricrea il programma come un aggiornamento, compreso il passaggio all'ultima versione della serie, l'unica pubblicata. Se PHP segnala un problema nuovo all'avvio torna il programma di prima.
- `apcu` e `yac` non si possono aggiungere a PHP-FPM: la loro memoria sarebbe condivisa tra i siti. Con LSPHP e FrankenPHP ogni sito ha la sua.
- Aggiungere o modificare un sito PHP ricarica la sua versione di PHP: le richieste in corso hanno 10 secondi per finire.
- I log ruotano ogni giorno e restano 14 giorni, con `logrotate` (`/etc/logrotate.d/nyra-*`). OpenLiteSpeed ruota i suoi da sé.
- Apache e PHP arrivano dai repository di Ondřej Surý, perché i due progetti non pubblicano binari propri. Di ogni serie c'è solo l'ultima versione.
- FrankenPHP arriva dal repository indicato da frankenphp.dev (`pkg.henderkes.com`), uno per serie di PHP e ognuno con la sua chiave: una serie nuova va aggiunta in `stack/frankenphp.go`. La versione unisce quella di PHP e quella del server (`8.5.14-1.14.3`), così si vedono gli aggiornamenti di entrambi.
- I suoi pacchetti contengono anche le librerie, cercate in `/usr/lib/php-zts/lib`: all'estrazione l'agent rende relativo quel percorso dentro i programmi (`relocate`).
- Un'app che serve dei siti non si può rimuovere.
- La cartella si cambia con `NYRA_HOME`. Fuori restano il servizio `nyra-<app>@<serie>`, il socket in `/run` e le librerie di sistema, installate con apt.
- Si possono installare solo versioni che l'indice ufficiale pubblica per la distribuzione e la CPU in uso.
- Firma e hash li verifica apt, con una configurazione separata e la sola chiave del produttore, inclusa nell'agent (`internal/stack/keys`). I pacchetti di MySQL sono file singoli con la firma accanto: li verifica `gpgv`, con la stessa regola. Così anche l'elenco degli SHA-256 di Node.js, che è un archivio e non un `.deb`.
- Gli script dei pacchetti non vengono eseguiti e i permessi setuid vengono tolti.
- `apt upgrade` **non aggiorna** queste app: vanno aggiornate dal pannello.
- L'agent cerca le versioni nuove delle app installate all'avvio e ogni 12 ore (dopo un errore, ogni 15 minuti) e non aggiorna mai da solo. `stack.list` risponde con l'ultimo esito, senza usare la rete; `stack.check` avvia subito un controllo. L'esito resta in memoria, non su disco.
- Si propone solo la versione più recente della stessa serie; per i web server anche la serie stabile successiva. Il pannello avvisa anche quando una serie è fuori supporto o lo sarà entro 90 giorni.
- Se un aggiornamento fallisce si torna alla versione precedente. Per i database, con i dati di prima (vedi i backup).
- La rimozione conserva i dati, salvo richiesta esplicita. Con i dati conservati non si può installare una versione più vecchia.
- MariaDB ascolta solo su `127.0.0.1`; l'utente `root` entra solo dal socket e solo come root di sistema.
- Per MySQL vale lo stesso. Le versioni sono quelle firmate con la chiave attuale di Oracle (da dicembre 2023), solo per CPU x86-64: per ARM Oracle non pubblica `.deb`.
- In MySQL sono spenti `performance_schema`, che occupa circa 250 MB, e il registro binario, che cresce sul disco per 30 giorni: si riattivano in `/nyra/etc/mysql/<serie>/my.cnf`.
- MySQL converte i dati al primo avvio della versione nuova. Senza la copia fatta prima dell'aggiornamento, dopo un errore la versione precedente potrebbe rifiutarli.
- PostgreSQL ha una serie per numero principale (`18`). Le versioni vengono dal repository ufficiale e dal suo archivio, che ha anche quelle vecchie. Ascolta solo su `127.0.0.1`; come `postgres` entra solo root di sistema, dal socket: `/nyra/server/postgresql/<serie>/current/usr/bin/psql -h /run/nyra-postgresql-<serie> -p <porta> -U postgres`.
- Con PostgreSQL si estrae anche `libpq`, perché quella della distribuzione può essere più vecchia. LLVM non si installa: serve solo a velocizzare query molto lunghe e occupa oltre 100 MB.
- I database di PostgreSQL usano la lingua `C.UTF-8`: con le altre, un aggiornamento del sistema può cambiare l'ordine delle parole e rovinare gli indici. Per ordinare secondo l'italiano si usa `COLLATE "it-x-icu"`.
- In `pg_hba.conf` la riga con `map=nyra` serve al pannello: senza, database e backup smettono di funzionare.
- Per passare a una serie successiva di PostgreSQL si installa accanto e vi si ripristinano i backup.
- MongoDB ascolta solo su `127.0.0.1` e chiede sempre l'accesso. L'utente `admin` di ogni serie ha la password in `/nyra/etc/mongodb/<serie>/admin-password`, leggibile solo da root e dal servizio: se la cambi in MongoDB, aggiorna anche il file, che serve al pannello.
- La cache di MongoDB è al minimo (256 MB) invece che a metà della RAM: si alza in `mongod.conf`, nella stessa cartella. Il programma occupa circa 500 MB di disco per versione, più di metà per `mongosh`, e gli strumenti per i backup. Chi l'ha installato prima che ci fossero deve aggiornarlo, o rimuoverlo conservando i dati e reinstallarlo.
- MongoDB richiede una CPU con AVX (o ARMv8.2-A): dove manca, il pannello lo dice invece di elencare le versioni. Ogni generazione ha una chiave sua: la 10 non comparirà finché non la si aggiunge in `mongodb.go`.
- Redis ascolta solo su `127.0.0.1` e sul socket, sempre con una password: senza, ogni sito leggerebbe i dati degli altri. Ogni serie ha la sua, in `/nyra/etc/redis/<serie>/redis.conf`, leggibile solo da root e dal servizio.
- I moduli di Redis 8 (ricerca, JSON, serie temporali, filtri) sono spenti per risparmiare circa 12 MB per istanza: si attivano togliendo il `#` nella configurazione.
- La chiave di Redis è quella in uso dal 16 dicembre 2026: la precedente (`5F4349D6BF53AA0C`) è stata compromessa e revocata.
- Node.js non è un servizio, è solo il programma: una serie per numero principale (`24`), dalla 16. Un'app lo usa mettendo nel `PATH` `/nyra/data/node/<serie>/bin` (i pacchetti globali) e `/nyra/server/node/<serie>/current/bin`. Con `current` prende gli aggiornamenti al riavvio successivo. I siti Node.js lo fanno da sé.
- `npm install -g` scrive in `/nyra/data/node/<serie>`, solo da root: così un aggiornamento non cancella i pacchetti. Quelli attivati con `corepack enable` invece vanno riattivati.
- Aggiornare una serie di Node.js riavvia i siti che la usano, e finché ce ne sono non si può rimuovere. Delle app avviate fuori da Nyra il pannello non sa nulla.
- Node.js è firmato da singole persone: quando ne arriva una nuova, le sue versioni non si installano finché la chiave non è in `keys/node.asc`.
- Le configurazioni in `editable` si modificano dal pannello (`stack.config.write`, solo admin: `redis.conf` contiene la password). Web server e PHP verificano il file e lo rileggono senza interrompere i siti; i database non sanno verificarlo, quindi si riavviano. Se qualcosa va storto torna il file di prima. L'ultima versione sostituita resta in `<file>.previous`.
- La riga che include le configurazioni dei siti non si può togliere. OpenLiteSpeed accetta con un avviso anche direttive che non conosce: il pannello lo mostra.
- Lo stato dei servizi nella dashboard viene da `systemctl show`, con una sola chiamata per tutti (`status.go`). Un servizio ha un problema se si è fermato per un errore, se continua a riavviarsi, se è ripartito da solo negli ultimi 15 minuti o se è acceso ma nessuno ascolta sulla sua porta. La porta si cerca in `/proc/net/tcp`: collegarsi per prova farebbe contare errori a MySQL e MariaDB.
- `stack.logs` legge il log degli errori di un'app o il journal del suo servizio. Serve il ruolo operator, perché quelli dei database possono contenere pezzi di query.
- Una nuova app è una `recipe` in più, da aggiungere anche a `StackAppId`.

### Composer

- Una sola copia per tutti i siti, in `/nyra/server/composer/latest/composer.phar` (`internal/stack/composer.go`). Arriva con il primo PHP, o al primo controllo degli aggiornamenti se PHP c'era già; tolto l'ultimo PHP sparisce al controllo successivo. Se il download non riesce, PHP si installa lo stesso e si riprova.
- Viene da getcomposer.org e la firma la verifica `gpgv` con la chiave inclusa nell'agent. La firma non copre il numero di versione, che quindi si confronta con quello scritto nel file.
- Un PHP troppo vecchio per l'ultima versione usa la LTS, in una cartella accanto. Quale serve lo dice getcomposer.org, non il codice.
- Si aggiorna solo dal pannello (`stack.composer.upgrade`, admin). `composer self-update` non funziona, perché i siti non possono scrivere lì; un `~/bin/composer` del sito ha la precedenza.
- La scheda Composer di un sito (`site.composer.*`, `internal/sites/composer.go`) lancia `install` o `update` con l'utente del sito e le protezioni degli script di deploy, uno alla volta. È solo per gli admin, come il terminale: un `composer.json` può contenere comandi qualsiasi.
- Il test vero è `TestComposerReal`, con `NYRA_TEST_COMPOSER=8.5`.

### Laravel

La scheda Laravel (`site.laravel.*`; `internal/sites/laravel.go`, `laravelunits.go`) compare nei siti PHP con un `artisan` e `laravel/framework` nel `composer.json`. Funziona con l'utente del sito e le protezioni degli script di deploy, e non aggiunge pacchetti al progetto.

- **Comandi**: Artisan e la compilazione degli asset, uno alla volta per sito e solo per gli admin, come il terminale. Artisan non può fare domande (`--no-interaction`).
- **Manutenzione**: `artisan down` con un codice segreto, che permette di vedere il sito lo stesso. Con `APP_MAINTENANCE_DRIVER` diverso da `file` lo stato non è sul disco e l'interruttore è spento.
- **`.env`**: prima di salvare lo controlla la libreria di Laravel. Il messaggio di errore non riporta il valore sbagliato, perché finirebbe nel registro delle operazioni. Se la configurazione è in cache viene rigenerata. Se intanto il file è cambiato, il salvataggio non riesce.
- **Attività pianificate**: un timer systemd avvia `schedule:run` ogni minuto, ognuno in un servizio suo (`nyra-<utente>-schedule@<ora>`). Come con cron, un'attività lunga non ferma le successive, e quelle in background arrivano alla fine (`ExitType=cgroup`; prima di systemd 250 `KillMode=process`).
- **Code**: di base `queue:work --stop-when-empty` una volta al minuto, senza niente di acceso a coda vuota; oppure un worker sempre acceso. Con `laravel/horizon` nel progetto si tiene acceso Horizon.
- Dopo un deploy da Git, Composer o una modifica di `.env` il worker riceve SIGTERM: finisce il job in corso e riparte con il codice nuovo. Spegnendo la coda o il sito, invece, un job ha 15 secondi per finire.
- I servizi ci sono solo finché il sito è abilitato, e non partono se manca `vendor/autoload.php`.
- I job falliti li legge `laravelqueue.php`, che usa le classi di Laravel: l'output di `queue:failed` è fatto per essere letto a occhio.
- I passi di deploy che si spuntano nella scheda Git sono righe dello script: l'agent non ne sa niente.
- Il test vero è `TestLaravelReal`, con `NYRA_TEST_LARAVEL=8.5`.

### Impostazioni con il modulo

- `stack.sessions` dice dove una versione di PHP (FPM, LSPHP o FrankenPHP) tiene le sessioni dei suoi siti e `stack.sessions.write` (solo admin) lo cambia (`internal/sites/sessions.go`). La scelta è in `sessions.json`, accanto al `php.ini`; una direttiva `session.save_handler` o `session.save_path` scritta nella configurazione di un sito vince
  - `disk`: la cartella `sessions` del sito
  - `memory`: un tmpfs da 256 MB al massimo, comune a tutti, in `/nyra/data/sites/ramsessions`, con una cartella per sito. Lo rifà systemd a ogni avvio
  - `redis`: ogni sito ha un suo utente di Redis (ACL) che legge solo le sue chiavi e non può elencare quelle degli altri: con la password comune ogni sito potrebbe rubare le sessioni altrui. Gli utenti sono in `sessions.conf`, incluso da `redis.conf`. Quel Redis non si può rimuovere finché serve
  - Memcached non c'è perché non separa i siti tra loro
- `stack.settings` elenca le impostazioni più comuni di un'app con valore, predefinito e limiti; `stack.settings.write` (solo admin) le salva. Il catalogo è in `internal/stack/settings_catalog.go`: per aggiungerne una basta una voce lì, il modulo nel pannello si costruisce da solo
- Il file resta l'unica fonte: si cambia solo il valore della direttiva, commenti e resto non si toccano. Poi vale lo stesso percorso di `stack.config.write`, con verifica e ritorno alla versione precedente
- I file inclusi da un altro (`!include`, `include`) non vengono letti: se cambiano la stessa direttiva, il modulo mostra il valore del file principale
- Per PHP il modulo ha le direttive più utili, divise per gruppi e con una ricerca. Le altre si scrivono nella scheda File: il JIT, percorsi e comandi mancano apposta
- `check` in `settingsFile` rifiuta combinazioni con cui il programma non partirebbe. Per PHP controlla che gli elenchi di OPcache stiano nella sua memoria: la verifica del `php.ini` non se ne accorge
- `appendonly` di Redis manca apposta: acceso dal file, Redis può ripartire vuoto

### Stima della RAM

- `stack.memory` (`internal/memory`) confronta la RAM con tre misure: adesso (cgroup, senza la cache dei file), uso normale (cache piene, poco traffico), caso peggiore (tutte le connessioni e le richieste PHP ammesse insieme). Con `change` stima i valori non ancora salvati
- È una stima: le formule stanno accanto alle impostazioni, in parte misurate su servizi a riposo. Le app Node.js senza un limite di memoria e Redis senza `maxmemory` non ne hanno uno, quindi conta ciò che usano ora
- Suggerisce valori più bassi partendo da chi pesa di più, ma non cambia niente da solo

## Accesso SSH ai siti

Ogni sito può avere il suo accesso SSH, SFTP e rsync, chiuso nella sua cartella (`internal/sites/ssh.go`, `jail.go`, `jail.sh`). Richiede Linux, l'nginx di Nyra e `openssh-server`.

- È attivo quando c'è almeno una chiave. Le password non valgono mai. Se la coppia la crea Nyra, la chiave privata si vede una volta sola e non viene conservata.
- Usa il server SSH del sistema: nessun processo in più. In `/etc/ssh/sshd_config.d/nyra-sites.conf` c'è un blocco che vale solo per il gruppo `nyra-ssh`. Prima di ricaricarlo si controlla che la configurazione sia valida e che per root non cambi niente, altrimenti si torna indietro. Tolta l'ultima chiave il file sparisce.
- sshd chiude l'utente in `/nyra/jail/<utente>`, montata in memoria dal servizio `nyra-jail-<utente>`, che la rifà a ogni avvio. Dentro ci sono `/usr` e `/nyra/server` in sola lettura, la cartella del sito e la sua home (`/nyra/data/sites/<utente>`). Non ci sono gli altri siti, `/etc` e `/run` del server, `sudo` funzionante o (da Linux 5.8) i processi altrui.
- `php`, `node` e `npm` sono nella versione del sito, o nella più recente se il sito non li usa; `php8.4` e simili ci sono sempre. `mysql` e `mysqldump` sono quelli di MariaDB o MySQL; `psql`, `pg_dump` e `pg_restore` quelli della serie più recente di PostgreSQL. `composer` usa il PHP del sito. PHP da riga di comando legge lo stesso `php.ini` del web, ma senza limite di memoria e senza funzioni disattivate (`disable_functions`): quelle proteggono dal codice raggiungibile dal web, mentre chi è qui ha già una shell.
- Non si possono inoltrare porte né aprire tunnel. La rete invece è quella del server: da dentro si raggiungono i servizi su `127.0.0.1`, come può già fare il codice del sito, e i database chiedono comunque la password.
- Non c'è un limite di CPU, memoria o disco per sessione.
- Togliere una chiave chiude tutte le sessioni del sito. PHP e l'app Node.js, che girano con lo stesso utente fuori dalla gabbia, restano accesi.
- Il test vero (`TestSiteSSHReal`) si lancia con `NYRA_TEST_SSH=1`, come root, solo in una macchina usa e getta con systemd: installa le app e modifica sshd.

## Terminale dei siti

La scheda Terminale di un sito (`site.terminal`, solo admin) apre una shell nella sua cartella (`internal/sites/terminal.go`). Richiede Linux e l'nginx di Nyra; non serve l'accesso SSH.

- Gira con l'utente del sito in un servizio systemd temporaneo, con le stesse protezioni degli script di deploy: scrive solo nella cartella del sito e nella sua home. Ha gli stessi comandi `php`, `composer`, `node` e `mysql` dell'accesso SSH.
- Chiudendo la pagina si chiude tutto ciò che la shell ha avviato. Cambiando scheda resta aperta.
- Dopo la risposta la connessione con l'agent è dedicata alla shell: in ingresso frame JSON (`input`, `resize`), in uscita byte senza frame.

## Account SFTP dei siti

Come gli account FTP, ma solo in SFTP: più account per sito, con password o chiave, che vedono soltanto i file (`internal/sites/sftp.go`, `sftp.sh`). Stessi requisiti dell'accesso SSH, da cui sono separati.

- Ogni account è un utente di sistema con lo stesso uid del sito: ciò che carica è già del sito. sshd lo chiude in `/nyra/jail/<account>`, dove `www` è la cartella del sito o una sua sottocartella, collegata a ogni avvio dal servizio `nyra-sftp-<account>`.
- Un secondo blocco di `nyra-sites.conf`, per il gruppo `nyra-sftp`, ammette solo `internal-sftp`: niente comandi, terminale o inoltro di porte. Un account resta nel gruppo finché esiste, e il file resta finché c'è almeno un account o una chiave: senza, si entrerebbe fuori dalla gabbia.
- La password ha almeno 12 caratteri e Nyra non la conserva. Contro chi prova a indovinarla ci sono solo i limiti di sshd (`PerSourcePenalties`, da OpenSSH 9.8).
- Sospendere, modificare o eliminare un account chiude le sue connessioni. Modificandolo si ricollega anche la cartella.
- La sottocartella serve a fare ordine, non a isolare: chi può caricare un `.php` dove il sito lo esegue arriva a tutto il sito.
- Non eliminare a mano l'utente di sistema di un sito: il suo uid verrebbe riusato dal prossimo, che ne possiederebbe i file.
- Il test vero è `TestSiteSFTPReal`: crea ed elimina un sito suo, ma modifica sshd.

### FTPS

Gli account con password possono entrare anche in FTPS, cioè FTP con TLS esplicito (`internal/sites/ftps.go`). L'FTP in chiaro viene rifiutato prima della password, e lo sono anche i trasferimenti senza TLS.

- Il server è `vsftpd`, dai pacchetti del sistema, installato su richiesta. Il suo servizio viene mascherato prima dell'installazione, perché accetterebbe FTP in chiaro; quello di Nyra è `nyra-ftps`, con la configurazione in `/nyra/panel/ftps`.
- È acceso solo se almeno un account è nel gruppo `nyra-ftps`, che `/etc/pam.d/nyra-ftps` richiede per entrare. La gabbia è quella di SFTP.
- Usa la porta 21 e, per i dati, 30000-30099. Nyra le apre in UFW quando il server si accende e toglie le sue regole quando si spegne. Non riapre una porta chiusa a mano: lo segnala.
- Il certificato è uno per tutto il server: quello creato da Nyra, di cui il pannello mostra l'impronta, o quello di un sito. Se il sito lo perde si torna al primo.
- I client non devono riusare la sessione TLS (`require_ssl_reuse=NO`), perché molti non lo fanno. Le connessioni dei dati si accettano solo dall'indirizzo di chi è entrato.
- Accessi e trasferimenti sono nel journal: `journalctl -t vsftpd`.
- Sulla famiglia RHEL si usa TLS 1.2: con TLS 1.3 il loro `vsftpd` perde la fine dei file inviati da alcuni client.

## WAF dei siti

Ogni sito può controllare le richieste prima che arrivino all'app (`internal/sites/waf.go`). Sono direttive di nginx nel file del sito: nessun processo in più.

- Tre stati: spento (nessuna direttiva), solo osserva (registra e lascia passare), attivo (403 per le regole, 429 per i limiti). Gli indirizzi bloccati a mano lo sono anche in «solo osserva».
- Le regole guardano l'indirizzo richiesto e lo User-Agent, non il contenuto dei moduli: un attacco dentro un POST passa. Non sostituisce gli aggiornamenti di CMS e plugin.
- Un'eccezione vale per un percorso esatto, o per ciò che inizia così se finisce con `*`. Il percorso è quello richiesto, non quello dopo i reindirizzamenti interni verso `index.php`.
- Con l'opzione Cloudflare il visitatore è quello di `CF-Connecting-IP`, accettato solo dalle reti di Cloudflare. L'elenco è in `cloudflareNetworks`: va aggiornato a mano se cambia.
- Gli eventi sono in `logs/waf.log` del sito, ruotato con gli altri; il pannello mostra gli ultimi 200.
- Se una nuova versione di Nyra cambia le regole, i siti con il WAF acceso si aggiornano all'avvio dell'agent.
- Il test vero (`TestWAFNginx`) avvia un nginx suo su 127.0.0.1:18080, senza root e senza toccare quello installato.

## Repository Git

Ogni sito può pubblicare i file da una o più repository, una per cartella (`internal/sites/git.go`, `gitrun.go`, `gitdeploy.go`). Richiede Linux, l'nginx di Nyra e `git`, che si installa dal pannello. Non vale per i reverse proxy.

- La repository può stare su un servizio come GitHub (pubblica, con token o con deploy key) o su questo server: in quel caso si aggiorna con `git push`, attraverso l'accesso SSH del sito.
- A ogni push il deploy è automatico, solo scaricato o ignorato (`mode`). L'avviso arriva dal webhook, `POST /api/git/webhook/<codice>`, che capisce GitHub, GitLab, Bitbucket, Gitea e Azure DevOps. Va bene anche `curl -X POST`: senza un ramo si controlla comunque se c'è qualcosa di nuovo. Conta solo il codice nell'indirizzo; la firma di GitHub non viene verificata.
- Git e gli script girano in un servizio systemd temporaneo, con l'utente del sito: possono scrivere solo nel sito e nella sua home, e alla fine non resta acceso niente. Uno script si ferma al primo errore, o dopo 30 minuti.
- Gli script trovano `php`, `composer`, `node`, `npm` e `mysql` nelle versioni del sito, `~/bin`, e le variabili `NYRA_DOMAIN`, `NYRA_BRANCH`, `NYRA_COMMIT`, `NYRA_PREVIOUS_COMMIT` e `NYRA_TRIGGER`. `CI` è `true`. Non trovano le credenziali della repository.
- Impostazioni, token e chiavi stanno in `git.json`, nella configurazione del sito, leggibile solo da root. Mentre git scarica stanno in una `/tmp` privata: il codice del sito, che ha lo stesso utente, in teoria potrebbe leggerli in quel momento. Usa deploy key in sola lettura.
- La copia della repository è in `/nyra/data/sites/<utente>/git/<id>.git`, fuori dal sito, con gli ultimi 100 commit. Nel sito quindi non c'è `.git`.
- Un deploy sostituisce i file della repository, anche se modificati a mano, e toglie quelli che non ci sono più. Quelli che git non conosce (`.env`, caricamenti, `vendor`) restano. Non è atomico: durante il deploy il sito può servire file vecchi e nuovi insieme.
- Se lo script non riesce i file nuovi restano, ma l'app Node.js non viene riavviata. Si torna indietro pubblicando un commit precedente; il database non cambia.
- I deploy partono uno alla volta su tutto il server, perché due build insieme possono esaurire la memoria. Si conservano gli ultimi 30 di ogni repository, con il log. Se l'agent si riavvia, quello in corso va rilanciato.
- La chiave del server della repository si accetta la prima volta e poi non può cambiare (`git/known_hosts` nella home del sito). I sottomoduli si scaricano con le stesse credenziali; Git LFS non è supportato.
- I backup dei file del sito non contengono `git.json` né la copia della repository.

## Firewall

Nyra usa UFW (`internal/firewall`), o firewalld sulla [famiglia RHEL](#famiglia-rhel). Con UFW le regole restano le sue: si leggono da `ufw show added` e valgono anche quelle scritte da terminale.

- La porta del pannello è riservata. La sua regola sta prima di tutte e dal pannello non si può togliere, limitare o bloccare. Il numero lo aggiunge il server a ogni richiesta (`panelPorts`), scartando quello eventualmente mandato dal browser. Con `NYRA_HOST=127.0.0.1` le porte riservate sono 80 e 443, quelle del reverse proxy.
- Il server chiede di proteggerla a ogni avvio (`firewall.protect`): cambiando `PORT` si apre quella nuova e si toglie la regola di quella vecchia. Se UFW non è installato non succede niente.
- Una regola scritta a mano che apre la porta del pannello solo ad alcuni indirizzi viene rispettata.
- Accendendo il firewall si aprono anche SSH (le porte lette da `sshd -T` e quelle su cui ascolta davvero), 80 e 443, se non c'è già una regola che le nomina.
- L'accensione, i blocchi e l'eliminazione di una regola che consente vanno confermati entro un minuto, altrimenti tornano i file di UFW di prima. L'attesa è in `/nyra/panel/firewall-pending.json`, quindi vale anche se l'agent o il server si riavviano.
- Vale la prima regola che corrisponde: quelle con un indirizzo vanno in cima, dopo il pannello; le altre in fondo.
- Le porte pubblicate da Docker scavalcano UFW, perché il traffico viene deviato prima. Nyra ricopia le regole in una tabella di nftables sua, `inet nyra_docker` (`docker.go`, `containers.go`), che guarda solo il traffico deviato da fuori verso le reti di Docker e controlla la porta pubblicata, non quella interna. Il traffico tra container, in uscita e dal server ai container non cambia.
- La protezione dei container si accende insieme al firewall, o dall'interruttore se il firewall era già acceso: fino ad allora non si tocca niente.
- La tabella è salvata in `/nyra/panel/firewall-docker.nft` e la ricarica `nyra-firewall-docker.service` prima che parta Docker. Ogni 5 secondi l'agent controlla se è sparita o se sono cambiate le regole di UFW o le reti: una regola aggiunta con `ufw` vale per i container dopo quel tempo.
- Per i container `limit` consente senza contare i tentativi, e le regole che Nyra non interpreta (nomi di applicazione, interfacce) non aprono niente.

## Aggiornamenti di sistema

La pagina Aggiornamenti (`internal/updates`) fa ciò che fa `apt upgrade`: aggiunge i pacchetti nuovi, non ne toglie, e lascia come sono le configurazioni modificate. L'elenco viene da `apt-get -s`, quindi è esattamente ciò che verrebbe installato.

- `update.sh` gira in uno scope di systemd suo, `nyra-system-update.scope`: un aggiornamento può riavviare l'agent, e non deve interrompersi. Stato e log sono in `/nyra/panel/updates`.
- È uno scope e non un servizio perché needrestart, alla fine, riavvia i servizi che usano librerie vecchie.
- Un'installazione rimasta a metà (`dpkg --configure -a`) viene completata prima di riprovare.
- Dal pannello si può riavviare il server, ma non mentre si installano pacchetti.

## Famiglia RHEL

Su RHEL, AlmaLinux e Rocky Linux 9 e 10 (`packages.RHEL()`) le app hanno le stesse cartelle sotto `/nyra`, ma arrivano dagli rpm. Le differenze sono in `internal/stack/rhel.go`.

- `internal/stack/rpm.go` legge gli indici dei repository, controlla hash e firme con le sole chiavi incluse nell'agent, estrae gli rpm ufficiali e sposta i file dove li mettono i pacchetti per Debian. Gli script degli rpm non vengono eseguiti.
- Le librerie di sistema arrivano da dnf. PHP e LSPHP usano anche EPEL, con il repository CRB del sistema che EPEL richiede, e poche librerie di Remi, che non sostituiscono quelle del sistema.
- **Apache** è quello del sistema (`httpd`): lo aggiorna dnf e ce n'è una versione sola. Il modulo che su Debian dà a ogni sito il suo utente qui non è pubblicato, quindi ogni sito ha il proprio Apache, `nyra-apache-*`, con il suo utente e una porta locale sua (`internal/sites/apache.go`).
- **SELinux** resta attivo. Il modulo `nyra` (`internal/selinux/nyra.cil`) dà le etichette ai file di `/nyra` e lo carica l'agent all'avvio, se manca o è cambiato. I programmi del sistema con regole proprie, come httpd e vsftpd, partono con `selinux.ExecStart`: altrimenti SELinux impedirebbe loro di leggere i siti.
- **firewalld** (`internal/firewall/firewalld.go`): Nyra legge e modifica la zona predefinita. Conta la priorità e non l'ordine: prima la porta del pannello, poi le regole con un indirizzo, dalla più recente, poi le altre, tra cui vincono i blocchi. Il limite di tentativi non c'è. Le descrizioni sono in `/nyra/panel/firewall-comments.json`. Le regole delle altre zone si vedono, ma non si modificano.
- Gli **aggiornamenti di sistema** usano `dnf upgrade` (`internal/updates/dnf.go`).

## Database e utenti

Si creano dal pannello per MariaDB, MySQL, PostgreSQL e MongoDB installati sotto `/nyra` (`internal/databases`), solo da admin. In Redis i database sono numerati e la password è una sola.

- Un utente entra solo da questo server (`nome@localhost`; in MongoDB è definito in `admin`) e ha tutti i permessi sui soli database assegnati. In MariaDB e MySQL `_` e `%` nel nome del database vengono preceduti da `\`: altrimenti l'accesso ad `a_b` varrebbe anche per `aXb`.
- La password non viene conservata né scritta nei log. Arriva al client dallo stdin o da un file leggibile solo da root, mai tra gli argomenti.
- Gli utenti creati a mano si vedono; si modificano solo quelli con lo stesso ambito. Gli amministratori (`root`, `admin`) non compaiono. Un accesso limitato, per esempio in sola lettura, resta com'è finché non lo si toglie.
- Eliminare un database toglie anche gli accessi, che altrimenti varrebbero per uno futuro con lo stesso nome. Prima, se non si sceglie diversamente, Nyra ne salva un backup.
- In PostgreSQL ogni tabella è di chi la crea. Perciò ogni database ha un ruolo proprietario, `nyra:<nome>:<caso>`, con cui non si entra: gli utenti ne fanno parte e, entrando, ne prendono il nome (`ALTER ROLE … IN DATABASE … SET role`). Così vedono e modificano tutti le stesse tabelle.
- In PostgreSQL chiunque può entrare in ogni database, se non lo si vieta: Nyra lo vieta per quelli che crea e per quelli di servizio. A un database creato a mano si dà accesso solo a mano; dopo un ripristino diventa di Nyra.
- MongoDB non ha database vuoti: quello nuovo contiene una collezione vuota, `nyra`.

## Backup

Riguardano i file dei siti e i database MariaDB, MySQL, PostgreSQL, MongoDB e Redis installati sotto `/nyra` (`internal/backups`), non quelli installati nel sistema.

- Un file compresso per database in `/nyra/backups/<app>/<serie>`, leggibile solo da root. L'elenco si ricava dai nomi dei file. Restano anche dopo la rimozione dell'app e dei suoi dati.
- Li fanno gli strumenti dell'istanza (`mariadb-dump`, `mysqldump`, `pg_dump`, `mongodump`, `redis-cli --rdb`), a servizio acceso. La copia è coerente per le tabelle InnoDB, per PostgreSQL e per Redis; in MongoDB e nelle tabelle MyISAM le scritture durante la copia possono entrarci in parte.
- Non contengono gli utenti dei database, né i database di sistema.
- Il ripristino verifica il file, salva il database attuale e poi lo sostituisce: ciò che non è nel backup sparisce. Va bene la stessa serie o una più recente. Redis viene riavviato, e con `appendonly yes` va prima disattivato.
- Il client SQL usa `--binary-mode`: il contenuto di un backup non può lanciare comandi come root.
- In PostgreSQL i dati si caricano in un database a parte, che prende il posto di quello di prima solo alla fine: serve lo spazio per entrambi, e se qualcosa va storto resta quello di prima. Li carica un utente temporaneo senza privilegi, perché le funzioni contenute nel backup, eseguite come `postgres`, potrebbero prendersi il server; solo schemi ed estensioni li crea l'amministratore. Non si ripristinano i permessi dati a mano (`GRANT`) né gli oggetti riservati agli amministratori, come i trigger sugli eventi: con questi il ripristino si ferma.
- I backup pianificati partono all'ora scelta, nel fuso del server; se era spento, appena riparte. Dopo un errore si riprova ogni ora. Si eliminano solo i più vecchi tra quelli pianificati, e solo dei database appena salvati. La pianificazione è in `/nyra/panel/backups.json`.
- Backup, installazioni e aggiornamenti vanno uno alla volta, nello stesso runner (`stack.job`).
- Ogni backup si può copiare anche fuori (`internal/remote`): S3 o compatibile, oppure SFTP. Vedi sotto.
- Ci si ferma quando sul disco resterebbero meno di 512 MB.
- L'aggiornamento di un database copia prima i suoi dati in `/nyra/data/<app>/<serie>.before-upgrade`: se fallisce tornano al loro posto, altrimenti la copia viene eliminata.

### File dei siti

- Un archivio `.tar.gz` in `/nyra/backups/files/<dominio>`, con tutta la cartella del sito. Nelle operazioni al posto dell'istanza c'è `files@<dominio>`; pianificazione e copie esterne sono le stesse dei database. Resta anche dopo l'eliminazione del sito.
- Non contiene certificati, impostazioni del sito, direttive aggiunte e database. Un file modificato durante la copia può entrarci a metà.
- L'agent è root e il sito può cambiare i propri file in quel momento: la lettura non esce mai dalla cartella, e dei collegamenti si salva solo la destinazione. Pipe, socket e dispositivi si saltano.
- Il ripristino estrae i file in una cartella accanto, in cui il sito non entra, e poi scambia le due: serve lo spazio per entrambe, e se qualcosa va storto prima il sito resta com'era. I file diventano dell'utente del sito e perdono i permessi speciali (setuid). Si può ripristinare anche in un altro sito.
- Dopo lo scambio si chiudono le sessioni SSH del sito e si riavvia la sua app Node.js, che vedrebbero ancora la cartella vecchia.

### Copie fuori dal server

- Una destinazione sola, in `/nyra/panel/backup-remote.json` (solo root, con le credenziali; il pannello non le mostra più). Prima di salvarla si prova a scrivere, elencare ed eliminare un file.
- I file hanno gli stessi nomi che in `/nyra/backups`. A ogni giro si confrontano i due elenchi e si copia ciò che manca: una copia interrotta si recupera da sola. Un giro parte dopo ogni backup, all'avvio dell'agent e una volta al giorno; dopo un errore, dopo un'ora.
- Là restano gli ultimi N backup pianificati di ogni database, anche quando qui sono già stati eliminati. Gli altri non si eliminano mai da soli. Con "Tutti" bastano credenziali che non possono eliminare.
- Un server nuovo con la stessa destinazione e la stessa cartella ritrova i backup e li ripristina. Due server non devono usare la stessa cartella: eliminerebbero l'uno i backup dell'altro.
- S3: indirizzi nella forma `endpoint/bucket`, firma v4 con il controllo del contenuto, a pezzi oltre i 64 MB. SFTP: con password o con la chiave di Nyra (`/nyra/panel/backup-key`); la chiave del server si conferma la prima volta e poi non può cambiare.
- I file non sono cifrati da Nyra: chi ha accesso alla destinazione può leggerli, e modificarli prima di un ripristino.
- Le copie hanno un runner a parte (`db.backup.job`): non bloccano installazioni e backup.

## Comandi

Da `apps/agent`:

```sh
go run .                # avvia l'agent, come `npm run dev:agent`; dopo una modifica va riavviato
go build -o nyra-agent .
go test ./...           # tutti i test
NYRA_TEST_DOCKER=1 go test ./contract   # anche con il Docker vero (crea e rimuove risorse nyra-test-*)
NYRA_TEST_PACKAGES=redis,nginx go test ./contract   # installa davvero: solo da root in una macchina usa e getta
NYRA_TEST_STACK=10.11.8,11.4.14 go test -run TestStackReal ./contract   # come sopra, per MariaDB sotto /nyra
NYRA_TEST_MYSQL=8.4.11,26.10.0.1 go test -run TestMySQLReal ./contract   # come sopra, per MySQL
NYRA_TEST_MONGODB=8.0.38,9.0.9 go test -run TestMongoDBReal ./contract   # come sopra, per MongoDB
NYRA_TEST_POSTGRESQL=17.10,18.6 go test -run TestPostgreSQLReal ./contract   # come sopra, per PostgreSQL: anche database, utenti e backup
NYRA_TEST_NODE=24.23.0,26.15.1 go test -run TestNodeReal ./contract   # come sopra, per Node.js
NYRA_TEST_NODE_SITES=24.23.0,26.15.1 go test -run TestNodeSitesReal ./contract   # come sopra, per i siti Node.js dietro nginx
NYRA_TEST_REDIS=7.4.10,8.12.2 go test -run TestRedisReal ./contract   # come sopra, per Redis
NYRA_TEST_OFFSITE= go test -run TestOffsiteReal ./contract   # come sopra: copie esterne con OpenSSH, o con il servizio S3 indicato
NYRA_TEST_S3=http://127.0.0.1:7070,bucket,chiave,segreto go test -run TestS3Real ./internal/remote   # non installa niente
NYRA_TEST_CONFIG=1 go test -run TestConfigReal ./contract   # come sopra: configurazioni e backup dei file dei siti, con nginx, Apache, PHP, Node.js, Redis e MariaDB
NYRA_TEST_CONFIG_APPS=openlitespeed,mysql,mongodb go test -run TestConfigAppsReal ./contract   # come sopra: configurazioni delle altre app
NYRA_TEST_SETTINGS=mysql,redis go test -run TestSettingsReal ./contract   # come sopra: impostazioni con il modulo; le app già installate tornano com'erano
NYRA_TEST_REWRITE=1 go test -run TestRewriteReal ./contract   # come sopra: cartella pubblica e riscrittura, con nginx, Apache e OpenLiteSpeed
NYRA_TEST_SSH=1 go test -run TestSiteSSHReal ./contract   # come sopra: accesso SSH ai siti, con nginx, PHP, Node.js e MariaDB
NYRA_TEST_SSH=1 go test -run TestSiteSFTPReal ./contract   # come root, dove l'nginx di Nyra c'è già: account SFTP dei siti
NYRA_TEST_SSH=1 go test -run TestSiteFTPSReal ./contract   # come sopra: FTPS, installa vsftpd
NYRA_TEST_NGINX=/nyra/server/nginx/current/usr/sbin/nginx go test -run "WAF|NginxCache" ./internal/sites   # regole del WAF e cache; NYRA_TEST_WAF_URLS=<file> prova anche indirizzi veri, che non devono essere bloccati
NYRA_TEST_LARAVEL=8.5 go test -run TestLaravelReal ./contract   # come root, dove nginx e PHP di Nyra ci sono già: un progetto Laravel da GitHub, con attività e code
NYRA_TEST_CRON=1 go test -run TestCronReal ./contract   # come root, dove l'nginx di Nyra c'è già: cron e statistiche di un sito
NYRA_TEST_GIT=1 go test -run TestGitReal ./contract   # come sopra: deploy da Git, webhook, script e coda, con nginx, PHP e Node.js
NYRA_TEST_GIT=1 go test -run TestGitAccessReal ./contract   # come sopra: deploy key, token, sottomoduli e git push
NYRA_TEST_FRANKENPHP=8.5 go test -run TestFrankenPHPReal ./contract   # come root, dove l'nginx di Nyra c'è già: un sito con FrankenPHP, classico e worker
NYRA_TEST_EXTENSIONS=8.4 go test -run TestExtensionsReal ./contract   # come root, con nginx e OpenLiteSpeed di Nyra e una serie di PHP non installata: estensioni di PHP-FPM, LSPHP e FrankenPHP
NYRA_TEST_FRANKENPHP=8.5 NYRA_TEST_FRANKENPHP_APPS=1 go test -run TestFrankenPHPApps ./contract   # come sopra: Laravel con Octane e la demo di Symfony, da GitHub
NYRA_TEST_WEB=1.28.3,8.3,8.4 go test -run TestWebReal ./contract   # come sopra: nginx (poi aggiornato), due PHP, Apache, OpenLiteSpeed
```

## Aggiungere un'operazione

1. Dichiarala in `@nyra/protocol`, rigenera lo schema e aggiungi i test in `contract/`.
2. Scrivi l'operazione e registrala in `handlers` con il suo ruolo minimo.
3. Leggi i campi con i metodi di `Operation.Payload`: non decodificare la richiesta in una struct, perché `encoding/json` ignora maiuscole e minuscole nei nomi e aggirerebbe la validazione.

Su Windows i test sui symlink vengono saltati senza la Modalità sviluppatore; su Linux girano tutti.

## Schema

`internal/protocol/agent-request.schema.json` e `internal/packages/catalog.json` sono generati da `@nyra/protocol`. Dopo una modifica a schemi o catalogo:

```sh
npm run schema -w @nyra/protocol
```

I `.refine()` di Zod **non** finiscono nello schema: quelli di `FsPath`, `FsName` e `SiteSettings` sono riscritti in `internal/protocol/refine.go`: se cambiano in Zod, vanno aggiornati anche lì. Lo stesso vale per i `.default()`: i campi omessi arrivano assenti.
