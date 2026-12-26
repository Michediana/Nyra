package stack

import (
	"regexp"

	"nyra/agent/internal/protocol"
)

// WebUser è l'utente di nginx e OpenLiteSpeed. Può leggere i file di tutti i
// siti, ma il codice di ogni sito gira con un utente suo (vedi il modulo sites).
const WebUser = "nyra-www"

// recipe descrive come installare un'app dai suoi pacchetti .deb ufficiali.
type recipe struct {
	ID          string `json:"id"` // gli id sono quelli di StackAppId
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	// Single: una sola versione installata alla volta (i web server)
	Single bool `json:"single"`

	account  string                             // utente del servizio, "nyra-<app>" se vuoto
	port     int                                // prima porta da provare, 0 se l'app non ne usa
	fixed    []int                              // porte obbligatorie, al posto di port
	packages func(series string) *regexp.Regexp // pacchetti da estrarre, tra quelli del repository apt
	skip     *regexp.Regexp                     // librerie richieste dai pacchetti ma inutili qui
	system   []string                           // altri pacchetti di sistema necessari
	binaries []string                           // di questi si verificano le librerie; percorsi relativi, anche con *
	versions func(distro, codename string) ([]Version, error)
	// extra sono pacchetti della distribuzione estratti insieme al programma
	extra []string
	// rootLogs: il programma parte da root e apre da root i propri log
	rootLogs bool
	// rotatesLogs: ruota i log da sé
	rotatesLogs bool
	// arrange completa il programma appena estratto in root
	arrange func(root string, p paths) error
	// config sono i file iniziali in p.etc(), per nome
	config func(p paths) (map[string]string, error)
	// secret è il file di config che contiene una password: lo legge solo il servizio
	secret string
	// prepare crea ciò che il servizio si aspetta di trovare
	prepare func(p paths) error
	// initialized: la cartella dei dati contiene già un database
	initialized func(p paths) bool
	initialize  func(p paths) command
	unit        func(p paths) string
	// migrate aggiorna i dati dopo un aggiornamento, a servizio avviato
	migrate func(p paths) command
	// ready dice quale processo risponde, vuoto se il programma sta ancora
	// partendo. Serve a chi per ricaricare si sostituisce con un processo nuovo
	ready func(p paths) string
	// test verifica la configurazione senza toccare il servizio
	test func(p paths) command
}

// source dice dove si trova una versione: in un repository apt oppure, se files
// non è vuoto, in singoli pacchetti con la firma accanto (<url>.asc).
type source struct {
	url, component string
	suite          string // se vuota è il nome della distribuzione, come "noble"
	key            []byte
	pin            string // versione del pacchetto, se il repository ne ha più d'una
	files          []string
}

type command []string

var recipes = []*recipe{nginx, apache, openlitespeed, php, mariadb, mysql, mongodb, redis}

func recipeByID(id string) *recipe {
	for _, app := range recipes {
		if app.ID == id {
			return app
		}
	}
	panic("no recipe for " + id)
}

// recipeOf: l'id è già validato dallo schema.
func recipeOf(request *protocol.Request) *recipe {
	return recipeByID(request.Operation.Payload.String("app"))
}

func always(expression string) func(string) *regexp.Regexp {
	compiled := regexp.MustCompile(expression)
	return func(string) *regexp.Regexp { return compiled }
}
