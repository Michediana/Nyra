// Package docker gestisce container, immagini, volumi, reti e progetti compose
// tramite il CLI docker, identico su ogni piattaforma.
package docker

import (
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// maxLogBytes: nel caso peggiore il JSON occupa 6 volte tanto, e deve stare in
// un frame da 8 MiB.
const maxLogBytes = 1024 * 1024

func docker(args ...string) (string, error) {
	stdout, stderr, err := system.Exec(nil, "docker", args...)
	return stdout, describe(stderr, err)
}

func describe(stderr string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("Docker non risulta installato (binario docker non trovato)")
	}
	if text := strings.TrimSpace(stderr); text != "" {
		return errors.New(text)
	}
	return errors.New("il daemon Docker non risponde")
}

// list esegue un comando che stampa un oggetto JSON per riga e converte ogni
// riga. Le righe non JSON (avvisi del CLI) vengono ignorate.
func list[In, Out any](convert func(In) Out, args ...string) ([]Out, error) {
	stdout, err := docker(append(args, "--format", "{{json .}}")...)
	if err != nil {
		return nil, err
	}
	out := []Out{}
	for _, line := range strings.Split(stdout, "\n") {
		var item In
		if json.Unmarshal([]byte(line), &item) == nil {
			out = append(out, convert(item))
		}
	}
	return out, nil
}

func shortID(id string) string { return id[:min(len(id), 12)] }

type infoResult struct {
	Installed        bool     `json:"installed"`
	DaemonRunning    bool     `json:"daemonRunning"`
	Version          *string  `json:"version"`
	ComposeAvailable bool     `json:"composeAvailable"`
	Message          *string  `json:"message"`
	Registries       []string `json:"registries"`
}

func Info(*protocol.Request) (any, error) {
	result := infoResult{Registries: []string{}}
	stdout, _, err := system.Exec(nil, "docker", "version", "--format", "{{json .}}")
	if errors.Is(err, exec.ErrNotFound) {
		message := "Docker non risulta installato su questo sistema"
		result.Message = &message
		return result, nil
	}
	result.Installed = true

	// con il daemon fermo il comando fallisce ma stampa comunque il client
	var version struct {
		Client, Server *struct{ Version string }
	}
	_ = json.Unmarshal([]byte(stdout), &version)
	if version.Client != nil {
		result.Version = &version.Client.Version
	}
	if version.Server != nil {
		result.Version = &version.Server.Version
		result.DaemonRunning = err == nil
	}
	_, composeErr := docker("compose", "version", "--short")
	result.ComposeAvailable = composeErr == nil

	if !result.DaemonRunning {
		message := "Docker è installato ma il daemon non è in esecuzione"
		result.Message = &message
		return result, nil
	}
	if stdout, err := docker("info", "--format", "{{json .RegistryConfig.IndexConfigs}}"); err == nil {
		var registries map[string]any
		_ = json.Unmarshal([]byte(stdout), &registries)
		for name := range registries {
			result.Registries = append(result.Registries, name)
		}
		sort.Strings(result.Registries)
	}
	return result, nil
}

type container struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Image     string `json:"image"`
	State     string `json:"state"`
	Status    string `json:"status"`
	Ports     string `json:"ports"`
	CreatedAt string `json:"createdAt"`
}

func Containers(*protocol.Request) (any, error) {
	type row struct{ ID, Names, Image, State, Status, Ports, CreatedAt string }
	containers, err := list(func(r row) container {
		return container{shortID(r.ID), r.Names, r.Image, r.State, r.Status, r.Ports, r.CreatedAt}
	}, "ps", "-a", "--no-trunc")
	if err != nil {
		return nil, err
	}
	return map[string]any{"containers": containers}, nil
}

func ContainerAction(request *protocol.Request) (any, error) {
	id, action := request.Operation.Payload.String("id"), request.Operation.Payload.String("action")
	args := []string{action, id}
	if action == "remove" {
		if request.Identity.Role != "admin" {
			return nil, errors.New("removing a container requires the admin role")
		}
		args = []string{"rm", "-f", id} // la UI chiede già conferma
	}
	_, err := docker(args...)
	return nil, err
}

// ContainerLogs restituisce insieme stdout e stderr del container.
func ContainerLogs(request *protocol.Request) (any, error) {
	tail := 200 // default di Zod
	if value := request.Operation.Payload.OptionalInt("tail"); value != nil {
		tail = *value
	}
	output, err := system.ExecTail(maxLogBytes, "docker", "logs", "--tail", strconv.Itoa(tail),
		request.Operation.Payload.String("id"))
	if err != nil {
		return nil, describe(output, err)
	}
	return map[string]any{"logs": output}, nil
}

type containerStats struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CPUPercent string `json:"cpuPercent"`
	MemUsage   string `json:"memUsage"`
	MemPercent string `json:"memPercent"`
}

func Stats(*protocol.Request) (any, error) {
	type row struct{ ID, Name, CPUPerc, MemUsage, MemPerc string }
	stats, err := list(func(r row) containerStats {
		return containerStats{shortID(r.ID), r.Name, r.CPUPerc, r.MemUsage, r.MemPerc}
	}, "stats", "--no-stream")
	if err != nil {
		return nil, err
	}
	return map[string]any{"stats": stats}, nil
}

type image struct {
	ID           string `json:"id"`
	Repository   string `json:"repository"`
	Tag          string `json:"tag"`
	Size         string `json:"size"`
	CreatedSince string `json:"createdSince"`
}

func Images(*protocol.Request) (any, error) {
	type row struct{ ID, Repository, Tag, Size, CreatedSince string }
	images, err := list(func(r row) image { return image(r) }, "images")
	if err != nil {
		return nil, err
	}
	return map[string]any{"images": images}, nil
}

func ImagePull(request *protocol.Request) (any, error) {
	reference := request.Operation.Payload.String("reference")
	return startJob("image.pull", reference, "docker pull "+reference, "pull", reference)
}

func ImageRemove(request *protocol.Request) (any, error) {
	_, err := docker("rmi", request.Operation.Payload.String("reference"))
	return nil, err
}

type volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
}

func Volumes(*protocol.Request) (any, error) {
	type row struct{ Name, Driver, Mountpoint string }
	volumes, err := list(func(r row) volume { return volume(r) }, "volume", "ls")
	if err != nil {
		return nil, err
	}
	return map[string]any{"volumes": volumes}, nil
}

func VolumeCreate(request *protocol.Request) (any, error) {
	_, err := docker("volume", "create", request.Operation.Payload.String("name"))
	return nil, err
}

func VolumeRemove(request *protocol.Request) (any, error) {
	_, err := docker("volume", "rm", request.Operation.Payload.String("name"))
	return nil, err
}

type network struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Scope   string `json:"scope"`
	Builtin bool   `json:"builtin"`
}

func isBuiltinNetwork(name string) bool {
	return slices.Contains([]string{"bridge", "host", "none"}, name)
}

func Networks(*protocol.Request) (any, error) {
	type row struct{ ID, Name, Driver, Scope string }
	networks, err := list(func(r row) network {
		return network{r.ID, r.Name, r.Driver, r.Scope, isBuiltinNetwork(r.Name)}
	}, "network", "ls")
	if err != nil {
		return nil, err
	}
	return map[string]any{"networks": networks}, nil
}

func NetworkCreate(request *protocol.Request) (any, error) {
	_, err := docker("network", "create", request.Operation.Payload.String("name"))
	return nil, err
}

func NetworkRemove(request *protocol.Request) (any, error) {
	name := request.Operation.Payload.String("name")
	if isBuiltinNetwork(name) {
		return nil, errors.New("le reti predefinite non possono essere rimosse")
	}
	_, err := docker("network", "rm", name)
	return nil, err
}

type jobMeta struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
}

var runner = jobs.NewRunner[jobMeta]("un'altra operazione docker è già in corso: attendi che finisca")

func startJob(kind, subject, label string, args ...string) (any, error) {
	started, err := runner.Start(jobMeta{kind, subject}, []jobs.Step{{Label: label, Binary: "docker", Args: args}}, nil)
	if err != nil {
		return nil, err
	}
	return started, nil
}

func Job(request *protocol.Request) (any, error) {
	status, meta, err := runner.Get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		jobMeta
	}{status, meta}, nil
}
