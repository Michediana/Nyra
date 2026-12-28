package protocol

import (
	"errors"
	"regexp"
	"strings"
)

// Controlli che in Zod sono dei .refine(), assenti dallo schema generato.
// Devono restare allineati a operations.ts.

var pathFields = []string{"path", "source", "destinationDir"}
var nameFields = []string{"name", "newName"}

// newUsername corrisponde a DbNewUsername.
var newUsername = regexp.MustCompile(`\A[A-Za-z0-9_][A-Za-z0-9_-]{0,31}\z`)

func refine(op Operation) error {
	if op.Type == "site.create" || op.Type == "site.update" {
		return refineSite(op.Payload)
	}
	if op.Type == "db.database.create" && op.Payload["password"] != nil {
		if name, _ := op.Payload["username"].(string); !newUsername.MatchString(name) {
			return errors.New("username: invalid username")
		}
	}
	if !strings.HasPrefix(op.Type, "fs.") {
		return nil
	}
	for _, field := range pathFields {
		if value, present := op.Payload[field]; present && !validFsPath(value) {
			return errors.New(field + ": invalid filesystem path")
		}
	}
	for _, field := range []string{"folder", "names"} {
		values, _ := op.Payload[field].([]any)
		for _, value := range values {
			if !validFsName(value) {
				return errors.New(field + ": invalid entry name")
			}
		}
	}
	for _, field := range nameFields {
		if value, present := op.Payload[field]; present && !validFsName(value) {
			return errors.New(field + ": invalid entry name")
		}
	}
	return nil
}

// refineSite corrisponde ai .refine() di SiteSettings.
func refineSite(settings Object) error {
	kind := settings.String("kind")
	if kind == "php" && settings["phpVersion"] == nil {
		return errors.New("phpVersion è obbligatorio per i siti PHP")
	}
	if kind == "proxy" && settings["proxyPort"] == nil {
		return errors.New("proxyPort è obbligatorio per i siti proxy")
	}
	if kind == "node" && (settings["nodeVersion"] == nil || settings["startCommand"] == nil) {
		return errors.New("nodeVersion e startCommand sono obbligatori per i siti Node.js")
	}
	if ssl, ok := settings.Object("ssl"); ok && ssl["mode"] == "manual" &&
		(ssl["certPath"] == nil || ssl["keyPath"] == nil) {
		return errors.New("certPath e keyPath sono obbligatori con SSL manuale")
	}
	return nil
}

// validFsPath corrisponde a FsPath: assoluto, in stile POSIX, normalizzato.
func validFsPath(value any) bool {
	path, ok := value.(string)
	if !ok || !strings.HasPrefix(path, "/") {
		return false
	}
	if path == "/" {
		return true
	}
	for _, segment := range strings.Split(path[1:], "/") {
		if !validFsName(segment) {
			return false
		}
	}
	return true
}

// validFsName corrisponde a FsName: una singola voce, senza separatori.
func validFsName(value any) bool {
	name, ok := value.(string)
	return ok && name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}
