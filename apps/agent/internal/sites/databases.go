package sites

import (
	"slices"

	"nyra/agent/internal/databases"
	"nyra/agent/internal/protocol"
)

// database è un collegamento: serve al pannello per mostrare quali database usa
// un sito. Può restare anche se il database viene eliminato.
type database struct {
	InstanceID string `json:"instanceId"`
	Name       string `json:"name"`
}

func LinkDatabase(request *protocol.Request) (any, error) {
	domain, link := databaseLink(request)
	if readRecord(domain) == nil {
		return nil, errNotFound
	}
	// prima del lock: interrogare un'istanza ferma può richiedere tempo
	if err := databases.Check(link.InstanceID, link.Name); err != nil {
		return nil, err
	}
	return nil, changeDatabases(domain, func(list []database) []database {
		if slices.Contains(list, link) {
			return list
		}
		return append(list, link)
	})
}

func UnlinkDatabase(request *protocol.Request) (any, error) {
	domain, link := databaseLink(request)
	return nil, changeDatabases(domain, func(list []database) []database {
		return slices.DeleteFunc(list, func(item database) bool { return item == link })
	})
}

func databaseLink(request *protocol.Request) (domain string, link database) {
	payload := request.Operation.Payload
	return payload.String("domain"), database{payload.String("instanceId"), payload.String("name")}
}

func changeDatabases(domain string, change func([]database) []database) error {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil {
		return errNotFound
	}
	r.Databases = change(r.Databases)
	return r.saveSettings()
}
