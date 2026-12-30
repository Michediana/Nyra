package protocol

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// Generato da Zod: `npm run schema -w @nyra/protocol`. Non modificare a mano.
//
//go:embed agent-request.schema.json
var requestSchema []byte

type Identity struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type Operation struct {
	Type    string
	Payload Object
}

type Request struct {
	ID        string
	Identity  Identity
	Operation Operation
	Content   []byte // solo se HasContent
}

// HasContent: il frame dopo la richiesta è un contenuto binario, non un'altra richiesta.
func (r *Request) HasContent() bool { return r != nil && r.Operation.Type == "fs.upload" }

// IsSession: dopo la risposta la connessione resta dedicata a questa richiesta.
func (r *Request) IsSession() bool { return r.Operation.Type == "site.terminal" }

type Response struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ErrInvalidJSON: il payload non è JSON e la connessione va chiusa.
var ErrInvalidJSON = errors.New("frame payload is not valid JSON")

// Validator ha uno schema compilato per ogni tipo di operazione, così gli
// errori riguardano solo l'operazione richiesta e non tutte le alternative.
type Validator struct {
	identity   *jsonschema.Schema
	operations map[string]*jsonschema.Schema
}

func NewValidator() (*Validator, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(requestSchema))
	if err != nil {
		return nil, err
	}
	const url = "nyra:///agent-request.json"
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(url, doc); err != nil {
		return nil, err
	}
	identity, err := compiler.Compile(url + "#/properties/identity")
	if err != nil {
		return nil, err
	}

	variants, ok := dig(doc, "properties", "operation", "oneOf").([]any)
	if !ok || len(variants) == 0 {
		return nil, errors.New("request schema has no operations")
	}
	operations := make(map[string]*jsonschema.Schema, len(variants))
	for i, variant := range variants {
		name, ok := dig(variant, "properties", "type", "const").(string)
		if !ok {
			return nil, fmt.Errorf("operation %d in request schema has no type", i)
		}
		operations[name], err = compiler.Compile(fmt.Sprintf("%s#/properties/operation/oneOf/%d", url, i))
		if err != nil {
			return nil, err
		}
	}
	return &Validator{identity: identity, operations: operations}, nil
}

// Parse valida un frame. Restituisce ErrInvalidJSON se non è JSON, un altro
// errore se è JSON ma non è una richiesta ammessa: in quel caso la richiesta ha
// solo il tipo, che serve a sapere se segue un contenuto.
func (v *Validator) Parse(payload []byte) (*Request, error) {
	raw, err := jsonschema.UnmarshalJSON(bytes.NewReader(payload))
	if err != nil {
		return nil, ErrInvalidJSON
	}
	message, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("expected an object")
	}
	id, ok := message["id"].(string)
	if !ok {
		return nil, errors.New("id must be a string")
	}
	operation, _ := message["operation"].(map[string]any)
	opType, _ := operation["type"].(string)
	rejected := &Request{Operation: Operation{Type: opType}}
	if err := v.identity.Validate(message["identity"]); err != nil {
		return rejected, fmt.Errorf("identity: %w", err)
	}
	schema, known := v.operations[opType]
	if !known {
		return nil, errors.New("unknown operation type")
	}
	if err := schema.Validate(operation); err != nil {
		hideValues(err)
		return rejected, fmt.Errorf("operation: %w", err)
	}
	parsed := Operation{Type: opType, Payload: operation["payload"].(map[string]any)}
	if err := refine(parsed); err != nil {
		return rejected, fmt.Errorf("operation: %w", err)
	}

	identity := message["identity"].(map[string]any)
	return &Request{
		ID: id,
		Identity: Identity{
			UserID:   identity["userId"].(string),
			Username: identity["username"].(string),
			Role:     identity["role"].(string),
		},
		Operation: parsed,
	}, nil
}

// hideValues toglie dall'errore i testi rifiutati: finisce nei log del server, e
// uno potrebbe essere una password.
func hideValues(err error) {
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return
	}
	if pattern, ok := invalid.ErrorKind.(*kind.Pattern); ok {
		pattern.Got = "…"
	}
	for _, cause := range invalid.Causes {
		hideValues(cause)
	}
}

func dig(value any, keys ...string) any {
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}
