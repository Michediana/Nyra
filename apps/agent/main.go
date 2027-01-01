// System agent privilegiato di Nyra: l'unico componente che tocca il sistema
// operativo.
package main

import (
	"fmt"
	"log"
	"os"

	"nyra/agent/internal/agent"
	"nyra/agent/internal/audit"
	"nyra/agent/internal/backups"
	"nyra/agent/internal/files"
	"nyra/agent/internal/firewall"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/selfupdate"
	"nyra/agent/internal/selinux"
	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
	"nyra/agent/internal/transport"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(selfupdate.Version)
		return
	}
	log.SetPrefix("[agent] ")

	validator, err := protocol.NewValidator()
	if err != nil {
		log.Fatalf("cannot load request schema: %v", err)
	}
	auditLog, err := audit.Open()
	if err != nil {
		log.Fatalf("cannot open audit log: %v", err)
	}
	if err := selinux.Prepare(); err != nil {
		log.Printf("cannot label the files for SELinux: %v", err)
	}
	path := transport.DefaultPath()
	listener, err := transport.Listen(path)
	if err != nil {
		log.Fatalf("cannot listen on %s: %v", path, err)
	}
	log.Printf("listening on %s (platform: %s)", path, system.Platform)
	if err := stack.RefreshLitespeedUnit(); err != nil {
		log.Printf("cannot refresh the OpenLiteSpeed service: %v", err)
	}
	firewall.Resume()
	go firewall.Watch()
	go selfupdate.Watch()
	go stack.WatchUpdates()
	go backups.Watch()
	go sites.Watch()
	go files.WatchTrash()
	go sites.WatchPushes()
	go sites.WatchStats()
	go sites.WatchWordPress()
	log.Fatal(agent.New(validator, auditLog).Serve(listener))
}
