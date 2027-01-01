package contract

import "testing"

func TestPanelChallengeIsValidated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_HOME="+t.TempDir()), ""}
	f.root = "\x00"
	const token, print = "abcdefghijklmnopqrstuvwx", "0123456789012345678901234567890123456789012"
	good := object{"domain": "pannello.test", "token": token, "response": token + "." + print}
	f.fails(t, "operator", "panel.challenge.publish", good, "requires the admin role")
	bads := map[string]string{"domain": "a;b", "token": "../../../../etc/passwd", "response": "x\n}server{"}
	for field, bad := range bads {
		payload := object{"domain": good["domain"], "token": good["token"], "response": good["response"]}
		payload[field] = bad
		f.fails(t, "admin", "panel.challenge.publish", payload, "")
	}
	f.ok(t, "admin", "panel.challenge.clear", object{})
	f.ok(t, "admin", "panel.challenge.clear", object{})
}
