package api

import (
	"context"
	"errors"
	"log"
	"net"
	"strconv"
	"time"

	"nyra/server/internal/agentclient"
)

// PanelPorts dice da quali porte si entra nel pannello. Se il server ascolta
// solo su questa macchina ci si arriva da un reverse proxy, sulle porte del web.
func PanelPorts(host, port string) ([]int, error) {
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return nil, errors.New("PORT non è una porta valida: " + port)
	}
	if host == "localhost" || net.ParseIP(host).IsLoopback() {
		return []int{80, 443}, nil
	}
	return []int{number}, nil
}

// ProtectPanel chiede all'agent di tenere aperte le porte del pannello, anche
// se sono cambiate dall'ultimo avvio. L'agent può partire dopo il server.
func ProtectPanel(ctx context.Context, panelPorts []int) {
	for {
		_, err := agentclient.Send(ctx, agentclient.Identity{UserID: "server", Username: "server", Role: "admin"},
			"firewall.protect", map[string]any{"panelPorts": panelPorts})
		var refused *agentclient.OperationError
		if err == nil {
			return
		}
		if errors.As(err, &refused) {
			log.Printf("firewall: porta del pannello non protetta: %v", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
