package stack

import (
	"testing"
)

func TestComposerChoice(t *testing.T) {
	for version, want := range map[string]int{"8.5.14": 80514, "8.5.14-1.14.3": 80514, "7.4": 70400, "5.6.40": 50640} {
		if got := phpID(version); got != want {
			t.Errorf("phpID(%s) = %d, want %d", version, got, want)
		}
	}
	releases := []composerRelease{{Version: "2.2.34", MinPHP: 50300, LTS: true}, {Version: "2.11.4", MinPHP: 70205}}
	for php, want := range map[string]string{"8.5.14": "latest", "7.2.5": "latest", "7.2.4": "2.2", "5.6.40": "2.2"} {
		if got, ok := newestComposer(releases, phpID(php)); !ok || got.folder() != want {
			t.Errorf("PHP %s: got %v", php, got)
		}
	}
	if got, ok := newestComposer(releases, phpID("5.2.17")); ok {
		t.Errorf("nothing supports PHP 5.2: %v", got)
	}
}

func TestComposerUpdateNotice(t *testing.T) {
	until := "2026-12-31"
	known := []composerRelease{{Version: "2.11.4"}, {Version: "2.2.34", LTS: true, SupportEndsAt: &until}}
	composerKnown.Store(&known)
	t.Cleanup(func() { composerKnown.Store(nil) })
	if got := describeComposer(composerRelease{Version: "2.11.3"}); got.Update == nil || *got.Update != "2.11.4" {
		t.Errorf("the update is missing: %v", got)
	}
	// alla LTS non si propone l'altra: è lì perché quel PHP non la regge
	if got := describeComposer(composerRelease{Version: "2.2.34", LTS: true}); got.Update != nil || got.SupportEndsAt == nil {
		t.Errorf("unexpected notice: %v", got)
	}
}
