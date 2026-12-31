package sites

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// cronSchedule è un orario di crontab: i valori ammessi per ogni campo.
type cronSchedule struct {
	minutes, hours, days, months, weekdays []int
	// either: con giorno del mese e della settimana indicati tutti e due, cron ne
	// vuole uno solo dei due
	either bool
}

var cronFields = []struct {
	name     string
	min, max int
	names    []string // dal valore min
}{
	{"minuto", 0, 59, nil},
	{"ora", 0, 23, nil},
	{"giorno del mese", 1, 31, nil},
	{"mese", 1, 12, []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{"giorno della settimana", 0, 7, weekdayNames},
}

var weekdayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

var cronShortcuts = map[string]string{
	"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@weekly": "0 0 * * 0",
	"@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *",
}

func parseCron(text string) (*cronSchedule, error) {
	fields := strings.Fields(strings.ToLower(text))
	if len(fields) == 1 && strings.HasPrefix(fields[0], "@") {
		full := cronShortcuts[fields[0]]
		if full == "" {
			return nil, fmt.Errorf("%q non si può usare: valgono @hourly, @daily, @weekly, @monthly e @yearly", fields[0])
		}
		fields = strings.Fields(full)
	}
	if len(fields) != len(cronFields) {
		return nil, errors.New("l'orario vuole cinque campi: minuto, ora, giorno del mese, mese e giorno della settimana")
	}
	values := make([][]int, len(fields))
	for i, field := range fields {
		var err error
		if values[i], err = parseCronField(field, i); err != nil {
			return nil, err
		}
	}
	for i, day := range values[4] { // la domenica è sia 0 sia 7
		values[4][i] = day % 7
	}
	slices.Sort(values[4])
	s := &cronSchedule{values[0], values[1], values[2], values[3], slices.Compact(values[4]),
		fields[2][0] != '*' && fields[4][0] != '*'}
	if s.next(time.Now()).IsZero() {
		return nil, errors.New("l'orario indica un giorno che non esiste")
	}
	return s, nil
}

func parseCronField(field string, index int) ([]int, error) {
	f := cronFields[index]
	invalid := fmt.Errorf("%s: %q non è valido, i valori vanno da %d a %d", f.name, field, f.min, f.max)
	number := func(text string) (int, bool) {
		if i := slices.Index(f.names, text); i >= 0 {
			return i + f.min, true
		}
		value, err := strconv.Atoi(text)
		return value, err == nil && value >= f.min && value <= f.max
	}
	out := []int{}
	for part := range strings.SplitSeq(field, ",") {
		span, every, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			var err error
			if step, err = strconv.Atoi(every); err != nil || step < 1 {
				return nil, invalid
			}
		}
		from, to := f.min, f.max
		if index == 4 {
			to = 6 // con "*" la domenica conta una volta sola, anche per i passi
		}
		if span != "*" {
			first, last, ranged := strings.Cut(span, "-")
			var ok bool
			if from, ok = number(first); !ok {
				return nil, invalid
			}
			if ranged {
				if to, ok = number(last); !ok || to < from {
					return nil, invalid
				}
			} else if !stepped {
				to = from
			}
		}
		for value := from; value <= to; value += step {
			out = append(out, value)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// matchesDay: s vale in quel giorno.
func (s *cronSchedule) matchesDay(day time.Time) bool {
	if !slices.Contains(s.months, int(day.Month())) {
		return false
	}
	month, week := slices.Contains(s.days, day.Day()), slices.Contains(s.weekdays, int(day.Weekday()))
	if s.either {
		return month || week
	}
	return month && week
}

// next è la prima volta dopo quel momento; zero se non succede mai.
func (s *cronSchedule) next(after time.Time) time.Time {
	year, month, first := after.Date()
	for i := range 366 * 9 { // tra due 29 febbraio possono passare otto anni
		day := time.Date(year, month, first+i, 12, 0, 0, 0, after.Location())
		if !s.matchesDay(day) {
			continue
		}
		for _, hour := range s.hours {
			for _, minute := range s.minutes {
				at := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, after.Location())
				if at.After(after) {
					return at
				}
			}
		}
	}
	return time.Time{}
}

// calendars sono le righe OnCalendar di systemd: con due righe basta che ne
// valga una.
func (s *cronSchedule) calendars() []string {
	list := func(values []int, all int) string {
		if len(values) == all {
			return "*"
		}
		out := []string{}
		for _, value := range values {
			out = append(out, strconv.Itoa(value))
		}
		return strings.Join(out, ",")
	}
	week := ""
	if len(s.weekdays) < 7 {
		names := []string{}
		for _, day := range s.weekdays {
			names = append(names, weekdayNames[day])
		}
		week = strings.Join(names, ",") + " "
	}
	line := func(week, days string) string {
		return fmt.Sprintf("%s*-%s-%s %s:%s:00", week, list(s.months, 12), days, list(s.hours, 24), list(s.minutes, 60))
	}
	if s.either {
		return []string{line("", list(s.days, 31)), line(week, "*")}
	}
	return []string{line(week, list(s.days, 31))}
}
