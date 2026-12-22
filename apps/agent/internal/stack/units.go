package stack

import (
	"fmt"
	"strings"
)

// String scrive il comando come lo vuole systemd.
func (c command) String() string {
	out := []string{}
	for _, arg := range c {
		if strings.Contains(arg, " ") {
			arg = `"` + arg + `"`
		}
		out = append(out, arg)
	}
	return strings.Join(out, " ")
}

// privileges sono i soli permessi di root che servono ai programmi che partono
// da root e poi passano all'utente del servizio. Va completata la riga.
const privileges = "CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_CHOWN CAP_DAC_OVERRIDE CAP_FOWNER CAP_KILL CAP_SYS_RESOURCE "

// webUnit è il servizio di un web server o di PHP. Il filesystem è in sola
// lettura tranne writable; extra sono altre righe di [Service].
func webUnit(p paths, name, kind string, start command, writable, extra string) string {
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto a ogni installazione.
[Unit]
Description=%[1]s (Nyra)
After=network-online.target
Wants=network-online.target

[Service]
Type=%[2]s
ExecStart=%[3]s
RuntimeDirectory=%[4]s
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=read-only
ProtectSystem=strict
ReadWritePaths=%[5]s
%[6]s
[Install]
WantedBy=multi-user.target
`, name, kind, start, p.runtimeName(), writable, extra)
}
