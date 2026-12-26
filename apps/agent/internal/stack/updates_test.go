package stack

import (
	"errors"
	"testing"
	"time"
)

func TestUpdateFor(t *testing.T) {
	list := []Version{ // dalla più recente
		{Version: "1.31.2", Series: "1.31", Support: "rolling"},
		{Version: "1.31.1", Series: "1.31", Support: "rolling"},
		{Version: "1.30.10", Series: "1.30", Support: "stable", Prerelease: true},
		{Version: "1.30.9", Series: "1.30", Support: "stable"},
		{Version: "1.28.4", Series: "1.28", Support: "eol"},
	}
	for _, c := range []struct {
		app             *recipe
		installed, want string
	}{
		{nginx, "1.28.3", "1.30.9"},   // si passa alla serie stabile
		{nginx, "1.31.1", "1.31.2"},   // più nuova della stabile: resta nella sua serie
		{nginx, "1.30.9", ""},         // né versioni di prova né rolling
		{mariadb, "1.28.3", "1.28.4"}, // mai un'altra serie
		{mariadb, "1.28.4", ""},
		{mariadb, "1.27.1", ""},
	} {
		got := ""
		if update := updateFor(c.app, newInstance(c.app, c.installed, 0), list); update != nil {
			got = update.Version
		}
		if got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.app.ID, c.installed, got, c.want)
		}
	}
}

// broken è un sistema in cui le versioni di alcune app non si leggono.
type broken struct {
	*simulated
	fail func(app *recipe) error
}

func (b broken) versions(app *recipe) ([]Version, error) {
	if err := b.fail(app); err != nil {
		return nil, err
	}
	return b.simulated.versions(app)
}

func TestCheckFailures(t *testing.T) {
	b := broken{&simulated{}, func(*recipe) error { return nil }}
	for _, app := range []*recipe{mariadb, redis} {
		instance := newInstance(app, map[*recipe]string{mariadb: "10.11.19", redis: "8.12.1"}[app], 1)
		instance.Installed = true
		b.list = append(b.list, instance)
	}
	b.fail = func(app *recipe) error {
		if app == redis {
			panic("formato inatteso")
		}
		return nil
	}
	if check(b, 0) == nil {
		t.Error("the failure should be reported")
	}
	instances, _ := b.instances()
	if at, failed := checkState(instances); at != nil || len(failed) != 1 || failed[0] != "Redis" {
		t.Errorf("unexpected state: %v %v", at, failed)
	}
	if got := describe(instances); *got[0].Update != "10.11.20" || got[1].Update != nil {
		t.Errorf("one failure should not hide the other updates: %+v", got)
	}

	b.fail = func(*recipe) error { return nil }
	if err := check(b, time.Hour); err != nil {
		t.Fatal(err)
	}
	// da qui in poi un errore non fa perdere ciò che si sapeva
	b.fail = func(*recipe) error { return errors.New("offline") }
	if check(b, 0) == nil {
		t.Error("the failure should be reported")
	}
	at, failed := checkState(instances)
	if got := describe(instances); at == nil || len(failed) != 2 || *got[1].Update != "8.12.2" {
		t.Errorf("unexpected state: %v %v %+v", at, failed, got)
	}
}
