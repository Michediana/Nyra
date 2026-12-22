package protocol

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// Object è un oggetto JSON già verificato dallo schema. Si legge un campo alla
// volta, senza passare da una struct: encoding/json abbina i campi ignorando
// maiuscole/minuscole, quindi una chiave "Service" non vista dallo schema
// potrebbe sovrascrivere "service".
//
// Un tipo diverso da quello atteso è un bug dell'agent e causa un panic, che
// diventa "internal agent error".
type Object map[string]any

func (o Object) String(key string) string {
	value := o.OptionalString(key)
	if value == nil {
		panic(fmt.Sprintf("field %q is missing", key))
	}
	return *value
}

// OptionalString restituisce nil se il campo è assente o null.
func (o Object) OptionalString(key string) *string {
	if o[key] == nil {
		return nil
	}
	value := o[key].(string)
	return &value
}

func (o Object) OptionalInt(key string) *int {
	if o[key] == nil {
		return nil
	}
	// ParseFloat perché per JSON Schema anche 80.0 e 8e1 sono interi
	number, err := strconv.ParseFloat(o[key].(json.Number).String(), 64)
	if err != nil {
		panic(err)
	}
	value := int(number)
	return &value
}

func (o Object) Bool(key string, missing bool) bool {
	if o[key] == nil {
		return missing
	}
	return o[key].(bool)
}

func (o Object) Strings(key string) []string {
	out := []string{}
	if o[key] != nil {
		for _, item := range o[key].([]any) {
			out = append(out, item.(string))
		}
	}
	return out
}

func (o Object) Object(key string) (Object, bool) {
	value, ok := o[key].(map[string]any)
	return value, ok
}
