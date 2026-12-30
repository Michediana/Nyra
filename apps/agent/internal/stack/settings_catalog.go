package stack

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"

	"nyra/agent/internal/system"
)

// Le impostazioni che il pannello mostra per ogni app. Per aggiungerne una basta
// una voce qui: il modulo si costruisce da questi elenchi. Devono valere per
// tutte le serie che si possono installare.
//
// Mancano di proposito quelle che un riavvio non basta a cambiare senza rischi:
// accendendo appendonly dal file, alcune versioni di Redis ripartono vuote.

const (
	memoryGroup      = "Memoria"
	processesGroup   = "Processi"
	connectionsGroup = "Connessioni"
	limitsGroup      = "Limiti"
	sessionsGroup    = "Sessioni"
	errorsGroup      = "Errori"
	speedGroup       = "Velocità"
	securityGroup    = "Sicurezza"
	otherGroup       = "Altro"
)

// Fuori di proposito: il JIT, che a seconda della serie si accende in modi
// diversi, e le direttive con percorsi o comandi. Restano nella scheda File.
var phpSettings = []setting{
	{Key: "memory", Group: memoryGroup, Label: "Memoria per richiesta", Kind: "size", Unit: "MB", Min: 32, Max: 65536, suffix: "M",
		Directive: "memory_limit", Default: "128", Hint: "Quanta RAM può usare al massimo una singola richiesta."},
	{Key: "opcache", Group: memoryGroup, Label: "Memoria di OPcache", Kind: "size", Unit: "MB", Min: 32, Max: 4096, mb: 1,
		Directive: "opcache.memory_consumption", Default: "128", Hint: "Tiene gli script già compilati. Se si riempie i siti rallentano."},

	{Key: "execution", Group: limitsGroup, Label: "Durata massima", Kind: "number", Unit: "secondi", Min: 1, Max: 3600, Zero: "senza limite",
		Directive: "max_execution_time", Default: "30", Hint: "Dopo quanto PHP interrompe uno script."},
	{Key: "input", Group: limitsGroup, Label: "Tempo per ricevere i dati", Kind: "number", Unit: "secondi", Min: 1, Max: 3600, Zero: "senza limite",
		Directive: "max_input_time", Default: "60", Hint: "Quanto può durare la lettura di moduli e file caricati. Se manca dal file vale la durata massima."},
	{Key: "upload", Group: limitsGroup, Label: "Dimensione dei caricamenti", Kind: "size", Unit: "MB", Min: 1, Max: 2000, suffix: "M",
		Directive: "upload_max_filesize", along: "post_max_size", margin: 8, Default: "2",
		Hint: "Cambia anche post_max_size. Oltre 128 MB va alzato anche il limite di Nginx, o quello del singolo sito."},
	{Key: "files", Group: limitsGroup, Label: "File per caricamento", Kind: "number", Unit: "file", Min: 1, Max: 1000,
		perSite: true, Directive: "max_file_uploads", Default: "20", Hint: "Quanti file si possono caricare insieme. Quelli in più vengono ignorati."},
	{Key: "inputVars", Group: limitsGroup, Label: "Campi per modulo", Kind: "number", Unit: "campi", Min: 100, Max: 1_000_000,
		Directive: "max_input_vars", Default: "1000", Hint: "Serve alto per moduli enormi, come le traduzioni di PrestaShop."},
	{Key: "socket", Group: limitsGroup, Label: "Attesa di altri server", Kind: "number", Unit: "secondi", Min: 1, Max: 3600,
		perSite: true, Directive: "default_socket_timeout", Default: "60", Hint: "Quanto aspettare la risposta di un indirizzo esterno. Le librerie basate su cURL usano un tempo loro."},
	{Key: "backtrack", Group: limitsGroup, Label: "Passi per espressione regolare", Kind: "number", Unit: "passi", Min: 100_000, Max: 100_000_000,
		perSite: true, Directive: "pcre.backtrack_limit", Default: "1000000", Hint: "Da alzare se con testi molto lunghi una pagina resta vuota o compare \"Backtrack limit exhausted\"."},

	{Key: "session", Group: sessionsGroup, Label: "Durata delle sessioni", Kind: "number", Unit: "secondi", Min: 60, Max: 31_536_000,
		perSite: true, Directive: "session.gc_maxlifetime", Default: "1440", Hint: "Dopo quanto tempo senza visite si perde l'accesso. Alcune applicazioni usano una durata loro."},
	{Key: "cookieLifetime", Group: sessionsGroup, Label: "Durata del cookie", Kind: "number", Unit: "secondi", Min: 60, Max: 31_536_000, Zero: "fino alla chiusura del browser",
		perSite: true, Directive: "session.cookie_lifetime", Default: "0", Hint: "Per restare collegati anche riaprendo il browser. Va alzata anche la durata delle sessioni."},
	{Key: "cookieHttpOnly", Group: sessionsGroup, Label: "Cookie nascosto a JavaScript", Kind: "switch", words: [2]string{"1", "0"},
		perSite: true, Directive: "session.cookie_httponly", Default: "off", Hint: "Consigliato: uno script malevolo nella pagina non può rubare l'accesso."},
	{Key: "cookieSecure", Group: sessionsGroup, Label: "Cookie solo in HTTPS", Kind: "switch", words: [2]string{"1", "0"},
		perSite: true, siteHint: "Accendilo solo se il sito usa sempre HTTPS: in HTTP l'accesso non funziona più.",
		Directive: "session.cookie_secure", Default: "off", Hint: "Accendilo solo se tutti i siti usano HTTPS: negli altri l'accesso non funziona più."},
	{Key: "cookieSameSite", Group: sessionsGroup, Label: "Cookie nelle richieste da altri siti", Kind: "choice",
		perSite: true, Directive: "session.cookie_samesite", Default: emptyOption, Options: []settingOption{
			{emptyOption, "Decide il browser"}, {"Lax", "Solo aprendo un link (Lax)"}, {"Strict", "Mai (Strict)"}, {"None", "Sempre, solo in HTTPS (None)"}},
		Hint: "Lax va bene quasi sempre. Alcuni pagamenti che riportano al sito con un modulo richiedono None."},
	{Key: "strictSessions", Group: sessionsGroup, Label: "Solo sessioni create dal sito", Kind: "switch", words: [2]string{"1", "0"},
		perSite: true, Directive: "session.use_strict_mode", Default: "off", Hint: "Consigliato: rifiuta i codici di sessione inventati da altri."},

	{Key: "errors", Group: errorsGroup, Label: "Errori nella pagina", Kind: "switch", words: [2]string{"On", "Off"},
		Directive: "display_errors", Default: "on", Hint: "Accendili solo mentre cerchi un problema: li vedono anche i visitatori."},
	{Key: "logErrors", Group: errorsGroup, Label: "Errori nei log", Kind: "switch", words: [2]string{"On", "Off"},
		perSite: true, Directive: "log_errors", Default: "off", Hint: "Conviene tenerli accesi: senza, di un problema non resta traccia."},
	{Key: "reporting", Group: errorsGroup, Label: "Quali errori segnalare", Kind: "choice",
		perSite: true, Directive: "error_reporting", Default: "E_ALL", Options: []settingOption{
			{"E_ALL", "Tutti"},
			{"E_ALL & ~E_DEPRECATED", "Tutti, tranne le funzioni superate"},
			{"E_ALL & ~E_DEPRECATED & ~E_NOTICE", "Anche senza le note"},
			{"E_ALL & ~E_DEPRECATED & ~E_NOTICE & ~E_WARNING", "Solo quelli gravi"}},
		Hint: "Vale sia per la pagina sia per i log. Molte applicazioni scelgono da sé."},

	{Key: "opcacheEnabled", Group: speedGroup, Label: "OPcache", Kind: "switch", words: [2]string{"1", "0"},
		Directive: "opcache.enable", Default: "on", Hint: "Senza, PHP ricompila ogni script a ogni richiesta: i siti diventano molto più lenti."},
	{Key: "opcacheFiles", Group: speedGroup, Label: "Script in OPcache", Kind: "number", Unit: "file", Min: 200, Max: 1_000_000,
		Directive: "opcache.max_accelerated_files", Default: "10000", Hint: "Da alzare con applicazioni grandi, come Magento o PrestaShop, o con molti siti. L'elenco sta nella memoria di OPcache."},
	{Key: "opcacheStrings", Group: speedGroup, Label: "Testi ripetuti in OPcache", Kind: "size", Unit: "MB", Min: 4, Max: 512, mb: 1,
		Directive: "opcache.interned_strings_buffer", Default: "8", Hint: "Fa parte della memoria di OPcache. Per applicazioni grandi va bene 16 o 32."},
	{Key: "opcacheCheck", Group: speedGroup, Label: "Controlla se i file cambiano", Kind: "switch", words: [2]string{"1", "0"},
		Directive: "opcache.validate_timestamps", Default: "on", Hint: "Se lo spegni, le modifiche ai siti si vedono solo riavviando PHP."},
	{Key: "opcacheInterval", Group: speedGroup, Label: "Ogni quanto controllare", Kind: "number", Unit: "secondi", Min: 1, Max: 3600, Zero: "a ogni richiesta",
		Directive: "opcache.revalidate_freq", Default: "2", Hint: "Per questo tempo, dopo una modifica, si può vedere ancora la versione vecchia."},
	{Key: "pathCache", Group: speedGroup, Label: "Cache dei percorsi", Kind: "size", Unit: "MB", Min: 1, Max: 64, suffix: "M",
		Directive: "realpath_cache_size", Default: "4", Hint: "Per ogni processo. Ricorda dove stanno i file, utile con applicazioni che ne hanno migliaia."},
	{Key: "pathCacheTime", Group: speedGroup, Label: "Durata della cache dei percorsi", Kind: "number", Unit: "secondi", Min: 1, Max: 86400, Zero: "spenta",
		Directive: "realpath_cache_ttl", Default: "120", Hint: "Dopo quanto PHP ricontrolla dove si trova un file."},

	{Key: "disabled", Group: securityGroup, Label: "Funzioni disattivate", Kind: "functions",
		perSite: true, siteHint: "Separate da virgole. Si aggiungono a quelle disattivate per tutti i siti. Valgono sul web, non per i comandi lanciati dal terminale.",
		Directive: "disable_functions", Default: "",
		Hint: "Separate da virgole. Valgono sul web, non per i comandi lanciati dal terminale o dai deploy: Composer funziona anche senza proc_open."},
	{Key: "urlOpen", Group: securityGroup, Label: "Aprire indirizzi come file", Kind: "switch", words: [2]string{"On", "Off"},
		perSite: true, Directive: "allow_url_fopen", Default: "on", Hint: "Alcuni plugin ne hanno bisogno per scaricare aggiornamenti. cURL funziona comunque."},
	{Key: "uploads", Group: securityGroup, Label: "Caricamento di file", Kind: "switch", words: [2]string{"On", "Off"},
		perSite: true, siteHint: "Se lo spegni, il sito non può più ricevere file dai visitatori o dal suo pannello.",
		Directive: "file_uploads", Default: "on", Hint: "Se lo spegni, nessun sito può più ricevere file dai visitatori o dal suo pannello."},
	{Key: "expose", Group: securityGroup, Label: "Mostra la versione di PHP", Kind: "switch", words: [2]string{"On", "Off"},
		perSite: true, Directive: "expose_php", Default: "on", Hint: "La scrive nelle risposte dei siti. Meglio spento."},

	{Key: "timezone", Group: otherGroup, Label: "Fuso orario", Kind: "timezone",
		perSite: true, siteHint: "Quello delle date mostrate dal sito, se non ne sceglie uno suo.",
		Directive: "date.timezone", Default: "UTC", Hint: "Quello delle date mostrate dai siti, se non ne scelgono uno loro."},
	{Key: "shortTags", Group: otherGroup, Label: "Tag brevi", Kind: "switch", words: [2]string{"On", "Off"},
		perSite: true, Directive: "short_open_tag", Default: "on", Hint: "Accetta <? al posto di <?php. Serve solo a codice molto vecchio."},
}

// checkPHP evita un valore con cui PHP non partirebbe: la verifica del file non
// se ne accorge, perché dalla riga di comando OPcache è spento.
func checkPHP(v settingValues) error {
	if v["opcache"] == "" || v["opcacheEnabled"] == "off" {
		return nil
	}
	// l'elenco degli script occupa fino a 80 byte per voce, già all'avvio
	reserved := v.number("opcacheStrings") + v.number("opcacheFiles")*80/(1<<20)
	if reserved > v.number("opcache")*3/4 {
		return fmt.Errorf("la memoria di OPcache non basta per i testi ripetuti e il numero di script scelti: servono almeno %.0f MB", math.Ceil(reserved*4/3))
	}
	return nil
}

func sqlSettings(packet, performance string) []setting {
	return []setting{
		{Key: "cache", Group: memoryGroup, Label: "Cache dei dati", Kind: "size", Unit: "MB", Min: 16, Max: 1 << 20, suffix: "M",
			Directive: "innodb_buffer_pool_size", Default: "128",
			Hint: "La più importante per la velocità: più dati ci stanno, meno si legge dal disco. Oltre 128 MB viene arrotondata a multipli di 128."},
		{Key: "temporary", Group: memoryGroup, Label: "Tabelle temporanee", Kind: "size", Unit: "MB", Min: 1, Max: 4096, suffix: "M",
			Directive: "tmp_table_size", along: "max_heap_table_size", Default: "16",
			Hint: "Fino a questa dimensione restano in memoria, poi passano sul disco. Cambia anche max_heap_table_size."},
		{Key: "performance", Group: memoryGroup, Label: "Statistiche per la diagnostica", Kind: "switch", words: [2]string{"ON", "OFF"},
			Directive: "performance_schema", Default: performance, Hint: "Servono solo ad analizzare problemi di velocità e occupano fino a 250 MB."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni massime", Kind: "number", Unit: "connessioni", Min: 10, Max: 10000,
			Directive: "max_connections", Default: "151", Hint: "Finite queste, i siti ricevono \"Too many connections\". Ognuna occupa memoria."},
		{Key: "idle", Group: connectionsGroup, Label: "Chiudi quelle inattive dopo", Kind: "number", Unit: "secondi", Min: 10, Max: 31_536_000,
			Directive: "wait_timeout", Default: "28800", Hint: "Vale per le connessioni che un programma lascia aperte senza usarle."},
		{Key: "packet", Group: limitsGroup, Label: "Dimensione massima di una query", Kind: "size", Unit: "MB", Min: 1, Max: 1024, suffix: "M",
			Directive: "max_allowed_packet", Default: packet, Hint: "Da alzare se importando un database compare \"packet too large\" o \"server has gone away\"."},
		{Key: "durability", Group: otherGroup, Label: "Scrittura su disco", Kind: "choice",
			Directive: "innodb_flush_log_at_trx_commit", Default: "1", Options: []settingOption{
				{"1", "A ogni modifica (sicura)"}, {"2", "Una volta al secondo (più veloce)"}, {"0", "Una volta al secondo, anche se il database si blocca"}},
			Hint: "Con \"una volta al secondo\" un'interruzione di corrente può far perdere l'ultimo secondo di modifiche."},
	}
}

func sqlBlocks(names ...string) func(series string) []string {
	return func(series string) []string {
		out := slices.Clone(names)
		for _, name := range names {
			out = append(out, name+"-"+series)
		}
		return out
	}
}

func phpFile() *settingsFile {
	return &settingsFile{name: "php.ini", syntax: phpSyntax, list: phpSettings, check: checkPHP}
}

var appSettings = map[string]*settingsFile{
	"php": phpFile(), "lsphp": phpFile(), "frankenphp": phpFile(),

	"mariadb": {name: "my.cnf", syntax: mysqlSyntax, blocks: sqlBlocks("mariadbd", "mysqld", "server", "mariadb"),
		list: sqlSettings("16", "off"), memory: sqlMemory(90, 3)},
	"mysql": {name: "my.cnf", syntax: mysqlSyntax, blocks: sqlBlocks("mysqld", "server"), overrides: "mysqld-auto.cnf",
		list: sqlSettings("64", "on"), memory: sqlMemory(170, 2)},

	"postgresql": {name: "postgresql.conf", syntax: postgresSyntax, overrides: "postgresql.auto.conf", list: []setting{
		{Key: "cache", Group: memoryGroup, Label: "Cache dei dati", Kind: "size", Unit: "MB", Min: 16, Max: 1 << 20, mb: 1.0 / 128, suffix: "MB",
			Directive: "shared_buffers", Default: "128", Hint: "Memoria condivisa per i dati più letti. Di solito si arriva a un quarto della RAM."},
		{Key: "work", Group: memoryGroup, Label: "Memoria per ordinamento", Kind: "size", Unit: "MB", Min: 1, Max: 2048, mb: 1.0 / 1024, suffix: "MB",
			Directive: "work_mem", Default: "4", Hint: "Per ogni ordinamento di ogni query: una query complessa può usarla più volte."},
		{Key: "maintenance", Group: memoryGroup, Label: "Memoria per la manutenzione", Kind: "size", Unit: "MB", Min: 1, Max: 16384, mb: 1.0 / 1024, suffix: "MB",
			Directive: "maintenance_work_mem", Default: "64", Hint: "Per creare indici, ripristinare backup e per la pulizia automatica."},
		{Key: "planner", Group: otherGroup, Label: "RAM che il sistema usa per i file", Kind: "size", Unit: "MB", Min: 1, Max: 1 << 20, mb: 1.0 / 128, suffix: "MB",
			Directive: "effective_cache_size", Default: "4096", Hint: "Non occupa memoria: aiuta a scegliere come eseguire le query. Metà o tre quarti della RAM."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni massime", Kind: "number", Unit: "connessioni", Min: 10, Max: 5000,
			Directive: "max_connections", Default: "100", Hint: "Ognuna è un processo e occupa diversi MB."},
		{Key: "slow", Group: otherGroup, Label: "Registra le query lente", Kind: "choice", Directive: "log_min_duration_statement", Default: "-1",
			Options: []settingOption{{"-1", "No"}, {"500", "Oltre mezzo secondo"}, {"1000", "Oltre 1 secondo"}, {"5000", "Oltre 5 secondi"}},
			Hint:    "Finiscono nel log degli errori, con il loro testo."},
		{Key: "durability", Group: otherGroup, Label: "Scrittura su disco", Kind: "choice", Directive: "synchronous_commit", Default: "on",
			Options: []settingOption{{"on", "A ogni modifica (sicura)"}, {"off", "Con un breve ritardo (più veloce)"}},
			Hint:    "Con il ritardo un'interruzione di corrente può far perdere le ultime modifiche, senza rovinare i dati."},
	}, memory: func(v settingValues) []MemoryPart {
		connections := v.number("connections")
		return []MemoryPart{
			{"programma", 25, 25}, {"cache dei dati", v.number("cache"), v.number("cache")},
			{count(connections, "connessioni"), min(10, connections) * 5, connections * (5 + v.number("work"))},
			{"manutenzione automatica", 0, v.number("maintenance")},
		}
	}},

	"mongodb": {name: "mongod.conf", syntax: yamlSyntax, list: []setting{
		{Key: "cache", Group: memoryGroup, Label: "Cache dei dati", Kind: "size", Unit: "MB", Min: 256, Max: 1 << 20, mb: 1024,
			Directive: "storage.wiredTiger.engineConfig.cacheSizeGB", Default: mongodbCache(), Hint: "256 MB è il minimo consentito. Nel file è scritta in GB."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni massime", Kind: "number", Unit: "connessioni", Min: 10, Max: 60000,
			Directive: "net.maxIncomingConnections", Default: "51200", Hint: "Ognuna occupa circa 1 MB."},
		{Key: "slow", Group: otherGroup, Label: "Considera lente le operazioni oltre", Kind: "number", Unit: "millisecondi", Min: 1, Max: 3_600_000,
			Directive: "operationProfiling.slowOpThresholdMs", Default: "100", Hint: "Vengono scritte nel log."},
	}, memory: func(v settingValues) []MemoryPart {
		// il limite predefinito è solo teorico
		connections := min(100, v.number("connections"))
		return []MemoryPart{{"programma", 150, 150}, {"cache dei dati", v.number("cache") * 1.1, v.number("cache") * 1.1},
			{count(connections, "connessioni"), min(10, connections), connections}}
	}},

	"redis": {name: "redis.conf", syntax: redisSyntax, list: []setting{
		{Key: "cache", Group: memoryGroup, Label: "Memoria massima", Kind: "size", Unit: "MB", Min: 8, Max: 1 << 20, Zero: "senza limite", suffix: "mb",
			Directive: "maxmemory", Default: "0", Hint: "Senza limite Redis cresce finché c'è RAM. Se scegli meno di ciò che contiene ora, i dati in più possono essere eliminati."},
		{Key: "policy", Group: memoryGroup, Label: "Quando è piena", Kind: "choice", Directive: "maxmemory-policy", Default: "noeviction",
			Options: []settingOption{{"noeviction", "Rifiuta i dati nuovi"}, {"allkeys-lru", "Elimina i dati meno usati di recente"},
				{"allkeys-lfu", "Elimina i dati usati meno spesso"}, {"volatile-lru", "Come sopra, ma solo tra quelli con una scadenza"},
				{"volatile-ttl", "Elimina quelli più vicini alla scadenza"}},
			Hint: "Per una cache scegli di eliminare i meno usati; se contiene code o sessioni è più sicuro rifiutare."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni massime", Kind: "number", Unit: "connessioni", Min: 10, Max: 60000,
			Directive: "maxclients", Default: "10000", Hint: "Finite queste, le altre vengono rifiutate."},
		{Key: "idle", Group: connectionsGroup, Label: "Chiudi quelle inattive dopo", Kind: "number", Unit: "secondi", Min: 10, Max: 31_536_000, Zero: "mai",
			Directive: "timeout", Default: "0", Hint: "Vale per le connessioni che un programma lascia aperte senza usarle."},
	}, memory: func(v settingValues) []MemoryPart {
		cache := v.number("cache")
		return []MemoryPart{{"programma", 6, 6}, {"dati", cache * 1.1, cache * 1.1}, {"salvataggio su disco", 0, cache * 0.3}}
	}},

	"nginx": {name: "nginx.conf", syntax: nginxSyntax, list: []setting{
		{Key: "upload", Group: limitsGroup, Label: "Dimensione massima di una richiesta", Kind: "size", Unit: "MB", Min: 1, Max: 65536, Zero: "senza limite", suffix: "m",
			block: "http", Directive: "client_max_body_size", Default: "1", Hint: "Il limite dei caricamenti per i siti che non ne hanno uno loro."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni per processo", Kind: "number", Unit: "connessioni", Min: 128, Max: 32768,
			block: "events", Directive: "worker_connections", Default: "512", Hint: "Un visitatore ne usa più di una."},
		{Key: "keepalive", Group: connectionsGroup, Label: "Tieni aperte le connessioni per", Kind: "number", Unit: "secondi", Min: 1, Max: 3600, Zero: "non tenerle aperte",
			block: "http", Directive: "keepalive_timeout", Default: "75", Hint: "Chi apre un'altra pagina entro questo tempo non deve ricollegarsi."},
		{Key: "workers", Group: otherGroup, Label: "Processi", Kind: "choice", Directive: "worker_processes", Default: "1",
			Options: []settingOption{{"auto", "Uno per ogni core"}, {"1", "1"}, {"2", "2"}, {"4", "4"}, {"8", "8"}}, Hint: "Quelli che rispondono ai visitatori."},
		{Key: "gzip", Group: otherGroup, Label: "Compressione", Kind: "switch", block: "http", Directive: "gzip", Default: "off", Hint: "Pagine, script e stili arrivano prima, in cambio di un po' di CPU."},
		{Key: "gzipLevel", Group: otherGroup, Label: "Livello di compressione", Kind: "number", Unit: "su 9", Min: 1, Max: 9,
			block: "http", Directive: "gzip_comp_level", Default: "1", Hint: "Vale per tutti i siti, se la compressione è accesa. 5 è un buon equilibrio: oltre usa più CPU e guadagna pochissimo."},
		{Key: "tokens", Group: otherGroup, Label: "Mostra la versione di Nginx", Kind: "switch", block: "http", Directive: "server_tokens", Default: "on", Hint: "Nelle pagine di errore e nelle risposte. Meglio spento."},
	}, memory: func(v settingValues) []MemoryPart {
		workers := v.number("workers")
		if v["workers"] == "auto" {
			workers = float64(runtime.NumCPU())
		}
		return []MemoryPart{{count(workers, "processi"), 2 + workers*2, 2 + workers*2},
			{count(workers*v.number("connections"), "connessioni"), 0, workers * v.number("connections") * 0.02}}
	}},

	// Apache e OpenLiteSpeed stanno dietro nginx: keep-alive, compressione,
	// log delle visite e versione visibile qui non cambiano niente, ci pensa lui.
	"apache": {name: "httpd.conf", syntax: apacheSyntax, list: []setting{
		{Key: "requests", Group: processesGroup, Label: "Richieste insieme", Kind: "number", Unit: "processi", Min: 5, Max: 256,
			Directive: "MaxRequestWorkers", Default: "256", Hint: "Le altre aspettano. Ognuna è un processo."},
		{Key: "ready", Group: processesGroup, Label: "Processi sempre pronti", Kind: "number", Unit: "processi", Min: 1, Max: 50,
			Directive: "MinSpareServers", Default: "5", Hint: "Quanti ne tiene liberi per la prossima richiesta. Con più processi un picco improvviso aspetta meno."},
		{Key: "spare", Group: processesGroup, Label: "Processi liberi al massimo", Kind: "number", Unit: "processi", Min: 2, Max: 50,
			Directive: "MaxSpareServers", Default: "10", Hint: "Finito il traffico, quelli in più si chiudono. Se è meno di quelli sempre pronti, contano quelli."},
		{Key: "recycle", Group: processesGroup, Label: "Ricambia un processo dopo", Kind: "number", Unit: "richieste", Min: 100, Max: 1_000_000, Zero: "mai",
			Directive: "MaxConnectionsPerChild", Default: "0", Hint: "Libera la memoria accumulata, se con i giorni Apache ne occupa sempre di più."},
		{Key: "log", Group: otherGroup, Label: "Dettaglio del log", Kind: "choice", Directive: "LogLevel", Default: "warn",
			Options: []settingOption{{"error", "Solo errori"}, {"warn", "Errori e avvisi"}, {"info", "Anche informazioni"}, {"debug", "Tutto, per cercare un problema"}},
			Hint:    "Vale anche per i log dei siti. \"Tutto\" riempie il disco in fretta: rimettilo com'era quando hai finito."},
	}, memory: func(v settingValues) []MemoryPart {
		requests := v.number("requests")
		idle := min(requests, max(v.number("spare"), v.number("ready")+1))
		return []MemoryPart{{"programma", 5, 5}, {count(requests, "richieste insieme"), idle * 3, requests * 3}}
	}},

	"openlitespeed": {name: "httpd_config.conf", syntax: litespeedSyntax, list: []setting{
		{Key: "workers", Group: processesGroup, Label: "Processi", Kind: "number", Unit: "processi", Min: 1, Max: 16,
			Directive: "httpdWorkers", Default: strconv.Itoa(min(16, runtime.NumCPU())), Hint: "Di solito uno per ogni core. Ognuno serve molte richieste insieme."},
		{Key: "connections", Group: connectionsGroup, Label: "Connessioni massime", Kind: "number", Unit: "connessioni", Min: 100, Max: 30000,
			block: "tuning", Directive: "maxConnections", Default: "2000", Hint: "Le altre aspettano in Nginx."},
		{Key: "timeout", Group: limitsGroup, Label: "Attesa massima", Kind: "number", Unit: "secondi", Min: 30, Max: 3600,
			block: "tuning", Directive: "connTimeout", Default: "30", Hint: "Dopo questo tempo senza risposta la richiesta si interrompe, in tutti i siti: tienila sopra la durata degli script PHP più lenti."},
		{Key: "log", Group: otherGroup, Label: "Dettaglio del log", Kind: "choice", block: "errorlog", Directive: "logLevel", Default: "WARN",
			Options: []settingOption{{"ERROR", "Solo errori"}, {"WARN", "Errori e avvisi"}, {"NOTICE", "Anche note"}, {"INFO", "Anche informazioni"}},
			Hint:    "Riguarda il log del server: quelli dei siti restano come sono."},
	}, memory: func(v settingValues) []MemoryPart {
		workers := v.number("workers")
		return []MemoryPart{{count(workers, "processi"), 6 + workers*3, 10 + workers*10}, {count(v.number("connections"), "connessioni"), 0, v.number("connections") * 0.03}}
	}},
}

// sqlMemory: base è ciò che il programma occupa da solo, each ogni connessione.
// Le tabelle temporanee piene sono rare: se ne conta una ogni dieci connessioni.
func sqlMemory(base, each float64) func(v settingValues) []MemoryPart {
	return func(v settingValues) []MemoryPart {
		cache, connections := v.number("cache"), v.number("connections")
		if cache > 128 {
			cache = math.Ceil(cache/128) * 128
		}
		out := []MemoryPart{{"programma", base, base}, {"cache dei dati", cache * 1.05, cache * 1.05},
			{count(connections, "connessioni"), min(10, connections) * each, connections * each},
			{"tabelle temporanee", 0, math.Ceil(connections/10) * v.number("temporary")}}
		if v["performance"] == "on" {
			out = append(out, MemoryPart{"statistiche", 250, 250})
		}
		return out
	}
}

func count(n float64, what string) string { return strconv.Itoa(int(n)) + " " + what }

// mongodbCache è quella che MongoDB si dà senza indicazioni: metà della RAM
// oltre il primo GB.
func mongodbCache() string {
	return strconv.Itoa(int(max(256, (system.ReadMemory().Total>>20-1024)/2)))
}
