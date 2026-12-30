package stack

import (
	"cmp"
	"fmt"
	"slices"
)

// SiteDirective è una direttiva scelta per un solo sito.
type SiteDirective struct{ Kind, Name, Value string }

// SiteSettings sono le impostazioni di PHP che un sito può cambiare, con il
// valore che hanno per tutti gli altri.
func (i Instance) SiteSettings() ([]settingState, error) {
	file, content, err := settingsOf(recipeByID(i.App), &i)
	if err != nil {
		return nil, err
	}
	out := []settingState{}
	for _, s := range file.states(i, content) {
		if s.perSite {
			s.Hint = cmp.Or(s.siteHint, s.Hint)
			out = append(out, s)
		}
	}
	return out, nil
}

// SiteDirectives controlla i valori scelti per un sito e li traduce nelle
// direttive di un pool di PHP-FPM.
func (i Instance) SiteDirectives(values map[string]string) ([]SiteDirective, error) {
	out := []SiteDirective{}
	if len(values) == 0 {
		return out, nil
	}
	settings, err := i.SiteSettings()
	if err != nil {
		return nil, err
	}
	for key := range values {
		if !slices.ContainsFunc(settings, func(s settingState) bool { return s.Key == key }) {
			return nil, fmt.Errorf("impostazione sconosciuta: %s", key)
		}
	}
	for _, s := range settings {
		value, ok := values[s.Key]
		if !ok {
			continue
		}
		if s.Kind == "functions" && s.Value != nil {
			value = *s.Value + "," + value // un sito non può riattivarle
		}
		text, err := s.format(value)
		if err != nil {
			return nil, err
		}
		kind := "php_value"
		if s.Group == securityGroup {
			kind = "php_admin_value"
		}
		if s.Kind == "switch" {
			kind, text = kind[:len(kind)-len("value")]+"flag", value
		}
		out = append(out, SiteDirective{kind, s.Directive, text})
	}
	return out, nil
}
