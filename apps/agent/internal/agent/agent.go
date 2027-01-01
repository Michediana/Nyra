// Package agent riceve le richieste dal socket e le smista alle operazioni.
package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"runtime/debug"
	"slices"
	"sync"

	"nyra/agent/internal/audit"
	"nyra/agent/internal/backups"
	"nyra/agent/internal/databases"
	"nyra/agent/internal/docker"
	"nyra/agent/internal/files"
	"nyra/agent/internal/firewall"
	"nyra/agent/internal/memory"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/selfupdate"
	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
	"nyra/agent/internal/updates"
)

// roles è in ordine crescente di permessi.
var roles = []string{"viewer", "operator", "admin"}

type handler struct {
	role string // ruolo minimo
	run  func(*protocol.Request) (any, error)
}

// handlers elenca le operazioni disponibili. Le altre sono riconosciute dallo
// schema ma rispondono "not implemented".
var handlers = map[string]handler{
	"service.restart": {"operator", func(r *protocol.Request) (any, error) {
		return system.RestartService(r.Operation.Payload.String("service"))
	}},

	// quali cartelle può usare ogni ruolo lo decide il package files
	"fs.list":          {"viewer", files.List},
	"fs.read":          {"viewer", files.Read},
	"fs.mkdir":         {"operator", files.Mkdir},
	"fs.rename":        {"operator", files.Rename},
	"fs.delete":        {"operator", files.Delete},
	"fs.write":         {"operator", files.Write},
	"fs.upload":        {"operator", files.Upload},
	"fs.upload.cancel": {"operator", files.CancelUpload},
	"fs.copy":          {"operator", files.Copy},
	"fs.move":          {"operator", files.Move},
	"fs.extract":       {"operator", files.Extract},
	"fs.compress":      {"operator", files.Compress},
	"fs.job":           {"operator", files.Job},
	"fs.size":          {"viewer", files.Size},

	"fs.permissions": {"operator", files.SetPermissions}, // il proprietario solo gli admin
	"fs.accounts":    {"admin", files.Accounts},

	"fs.trash":          {"operator", files.Trash},
	"fs.trash.list":     {"operator", files.TrashList},
	"fs.trash.restore":  {"operator", files.TrashRestore},
	"fs.trash.delete":   {"operator", files.TrashDelete},
	"fs.trash.settings": {"admin", files.SetTrash},

	"site.list":        {"viewer", sites.List},
	"site.job":         {"viewer", sites.Job},
	"site.toggle":      {"operator", sites.Toggle},
	"site.create":      {"admin", sites.Create},
	"site.app.logs":    {"viewer", sites.AppLogs},
	"site.app.restart": {"operator", sites.RestartApp},
	"site.app.status":  {"viewer", sites.AppStatus},
	"site.app.power":   {"operator", sites.PowerApp},
	"site.app.read":    {"admin", sites.ReadApp}, // le variabili contengono password
	"site.app.write":   {"admin", sites.WriteApp},
	"site.app.prepare": {"admin", sites.PrepareApp},
	"site.update":      {"admin", sites.Update},
	"site.delete":      {"admin", sites.Delete},
	"site.ssl.issue":   {"admin", sites.IssueCertificate},
	"site.ca":          {"viewer", sites.Authority}, // solo il certificato, che è pubblico

	"site.logs":             {"viewer", sites.Logs},
	"site.config.read":      {"admin", sites.ReadConfig},
	"site.config.write":     {"admin", sites.WriteConfig},
	"site.php.read":         {"viewer", sites.ReadPHP},
	"site.php.write":        {"admin", sites.WritePHP},
	"site.waf.read":         {"viewer", sites.ReadWAF},
	"site.waf.write":        {"admin", sites.WriteWAF},
	"site.cache.read":       {"viewer", sites.ReadCache},
	"site.cache.write":      {"admin", sites.WriteCache},
	"site.cache.stats":      {"viewer", sites.CacheStats},
	"site.cache.browser":    {"admin", sites.WriteBrowserCache},
	"site.cache.rules":      {"admin", sites.WriteCacheRules},
	"site.cache.clear":      {"operator", sites.ClearCache},
	"site.ssh.get":          {"viewer", sites.SSH},
	"site.ssh.key.add":      {"admin", sites.AddSSHKey},
	"site.ssh.key.remove":   {"admin", sites.RemoveSSHKey},
	"site.sftp.list":        {"viewer", sites.SFTP},
	"site.sftp.create":      {"admin", sites.CreateSFTP},
	"site.sftp.update":      {"admin", sites.UpdateSFTP},
	"site.sftp.delete":      {"admin", sites.DeleteSFTP},
	"site.ftps.install":     {"admin", sites.InstallFTPS},
	"site.ftps.certificate": {"admin", sites.SetFTPSCertificate},

	"site.git.get":           {"viewer", sites.Git}, // script e webhook solo agli admin
	"site.git.deployment":    {"viewer", sites.GitDeployment},
	"site.git.deploy":        {"operator", sites.DeployGit},
	"site.git.fetch":         {"operator", sites.FetchGit},
	"site.git.cancel":        {"operator", sites.CancelGit},
	"site.git.install":       {"admin", sites.InstallGit},
	"site.git.key.create":    {"admin", sites.CreateGitKey},
	"site.git.refs":          {"admin", sites.GitRefs},
	"site.git.save":          {"admin", sites.SaveGit},
	"site.git.remove":        {"admin", sites.RemoveGit},
	"site.git.webhook.reset": {"admin", sites.ResetGitWebhook},
	"site.git.webhook":       {"viewer", sites.GitWebhook}, // la manda il server: conta il codice segreto

	// esegue i comandi scritti nel composer.json: è come avere una shell
	"site.composer.get": {"viewer", sites.ReadComposer},
	"site.composer.run": {"admin", sites.RunComposer},
	"site.composer.job": {"viewer", sites.ComposerJob},

	// Artisan esegue il codice del sito: un comando qualsiasi è come avere una shell
	"site.laravel.get":         {"viewer", sites.ReadLaravel}, // il codice per vedere il sito chiuso non ai viewer
	"site.laravel.logs":        {"viewer", sites.LaravelLogs},
	"site.laravel.job":         {"admin", sites.LaravelJob}, // l'output può contenere segreti
	"site.laravel.run":         {"admin", sites.RunLaravel},
	"site.laravel.cancel":      {"admin", sites.CancelLaravel},
	"site.laravel.commands":    {"admin", sites.LaravelCommands},
	"site.laravel.schedule":    {"operator", sites.LaravelSchedule},
	"site.laravel.failed":      {"operator", sites.LaravelFailed},
	"site.laravel.failed.run":  {"operator", sites.RunLaravelFailed},
	"site.laravel.maintenance": {"operator", sites.SetLaravelMaintenance},
	"site.laravel.env.read":    {"admin", sites.ReadLaravelEnv}, // contiene password
	"site.laravel.env.write":   {"admin", sites.WriteLaravelEnv},
	"site.laravel.write":       {"admin", sites.WriteLaravel},

	// WordPress
	"site.wordpress.list":        {"viewer", sites.ListWordPress},
	"site.wordpress.get":         {"viewer", sites.ReadWordPress},
	"site.wordpress.logs":        {"admin", sites.LogsWordPress},   // può contenere segreti
	"site.wordpress.job":         {"operator", sites.WordPressJob}, // l'output dei comandi liberi solo agli admin
	"site.wordpress.cancel":      {"admin", sites.CancelWordPress},
	"site.wordpress.install":     {"admin", sites.InstallWordPress},
	"site.wordpress.run":         {"admin", sites.RunWordPress},
	"site.wordpress.update":      {"operator", sites.UpdateWordPress},
	"site.wordpress.search":      {"admin", sites.SearchWordPress},
	"site.wordpress.extension":   {"admin", sites.ExtensionWordPress},
	"site.wordpress.settings":    {"admin", sites.SettingsWordPress},
	"site.wordpress.maintenance": {"operator", sites.MaintenanceWordPress},
	"site.wordpress.login":       {"admin", sites.LoginWordPress},
	"site.wordpress.password":    {"admin", sites.PasswordWordPress},
	"site.wordpress.security":    {"admin", sites.SecureWordPress},
	"site.wordpress.protect":     {"admin", sites.ProtectWordPress},
	"site.wordpress.point":       {"operator", sites.PointWordPress},
	"site.wordpress.copy":        {"admin", sites.CopyWordPress},
	"site.wordpress.move":        {"admin", sites.MoveWordPress},
	"site.wordpress.verify":      {"operator", sites.VerifyWordPress}, // la riparazione solo agli admin

	// un comando qualsiasi è come avere una shell, e può contenere password
	"site.cron.list":   {"viewer", sites.CronJobs}, // i comandi solo agli admin
	"site.cron.save":   {"admin", sites.SaveCron},
	"site.cron.delete": {"admin", sites.DeleteCron},
	"site.cron.run":    {"operator", sites.RunCron},
	"site.cron.logs":   {"operator", sites.CronLogs},

	"site.stats.live":    {"viewer", sites.LiveStats},
	"site.stats.history": {"viewer", sites.StatsHistory},
	"site.stats.usage":   {"viewer", sites.StatsUsage},

	"site.terminal": {"admin", sites.OpenTerminal},

	"site.database.link":   {"admin", sites.LinkDatabase},
	"site.database.unlink": {"admin", sites.UnlinkDatabase},

	"docker.info":             {"viewer", docker.Info},
	"docker.job":              {"viewer", docker.Job},
	"docker.stats":            {"viewer", docker.Stats},
	"docker.container.list":   {"viewer", docker.Containers},
	"docker.container.logs":   {"viewer", docker.ContainerLogs},
	"docker.container.action": {"operator", docker.ContainerAction}, // "remove" solo admin
	"docker.image.list":       {"viewer", docker.Images},
	"docker.image.pull":       {"operator", docker.ImagePull},
	"docker.image.remove":     {"admin", docker.ImageRemove},
	"docker.network.list":     {"viewer", docker.Networks},
	"docker.network.create":   {"operator", docker.NetworkCreate},
	"docker.network.remove":   {"admin", docker.NetworkRemove},
	"docker.volume.list":      {"viewer", docker.Volumes},
	"docker.volume.create":    {"operator", docker.VolumeCreate},
	"docker.volume.remove":    {"admin", docker.VolumeRemove},
	"docker.compose.list":     {"viewer", docker.ComposeList},
	"docker.compose.read":     {"operator", docker.ComposeRead}, // può contenere password
	"docker.compose.write":    {"admin", docker.ComposeWrite},
	"docker.compose.delete":   {"admin", docker.ComposeDelete},
	"docker.compose.action":   {"operator", docker.ComposeAction},

	"pkg.status":          {"viewer", packages.Status},
	"pkg.job":             {"viewer", packages.Job},
	"pkg.service.restart": {"operator", packages.RestartService},
	"pkg.apply":           {"admin", packages.Apply},
	"db.instances":        {"viewer", databases.Instances},

	"db.database.create": {"admin", databases.CreateDatabase},
	"db.database.delete": {"admin", backups.DeleteDatabase},
	"db.user.create":     {"admin", databases.CreateUser},
	"db.user.update":     {"admin", databases.UpdateUser},
	"db.user.delete":     {"admin", databases.DeleteUser},

	"db.backup.list":     {"viewer", backups.List},
	"db.backup.create":   {"operator", backups.Create},
	"db.backup.restore":  {"admin", backups.Restore},
	"db.backup.delete":   {"admin", backups.Delete},
	"db.backup.read":     {"admin", backups.Read},
	"db.backup.schedule": {"admin", backups.SetSchedule},

	"db.backup.fetch":         {"admin", backups.Fetch},
	"db.backup.job":           {"viewer", backups.CopyJob},
	"db.backup.remote.set":    {"admin", backups.SetOffsite},
	"db.backup.remote.remove": {"admin", backups.RemoveOffsite},
	"db.backup.remote.key":    {"admin", backups.OffsiteKey},
	"db.backup.remote.sync":   {"operator", backups.SyncOffsite},

	"firewall.status":      {"viewer", firewall.Status},
	"firewall.job":         {"viewer", firewall.Job},
	"firewall.enable":      {"admin", firewall.Enable},
	"firewall.disable":     {"admin", firewall.Disable},
	"firewall.rule.add":    {"admin", firewall.AddRule},
	"firewall.rule.remove": {"admin", firewall.RemoveRule},
	"firewall.docker":      {"admin", firewall.ProtectDocker},
	"firewall.confirm":     {"admin", firewall.Confirm},
	"firewall.cancel":      {"admin", firewall.Cancel},
	"firewall.install":     {"admin", firewall.Install},
	"firewall.protect":     {"admin", firewall.Protect}, // la manda il server quando parte

	// le manda il server mentre chiede il certificato del pannello
	"panel.challenge.publish": {"admin", sites.PublishChallenge},
	"panel.challenge.clear":   {"admin", sites.ClearChallenge},

	"nyra.update":            {"viewer", selfupdate.Status},
	"nyra.update.job":        {"viewer", selfupdate.Job},
	"nyra.update.check":      {"admin", selfupdate.Check},
	"nyra.update.install":    {"admin", selfupdate.Install},
	"system.updates":         {"viewer", updates.Status},
	"system.updates.job":     {"viewer", updates.Job},
	"system.updates.check":   {"admin", updates.Check},
	"system.updates.install": {"admin", updates.Install},
	"system.reboot":          {"admin", updates.Reboot},

	"stack.list":             {"viewer", stack.List},
	"stack.versions":         {"viewer", stack.Versions},
	"stack.job":              {"viewer", stack.Job},
	"stack.check":            {"operator", stack.Check},
	"stack.service":          {"operator", stack.Service},
	"stack.status":           {"viewer", stack.Status},
	"stack.logs":             {"operator", stack.Logs},    // possono contenere pezzi di query
	"stack.config.read":      {"admin", stack.ReadConfig}, // redis.conf contiene la password
	"stack.config.write":     {"admin", stack.WriteConfig},
	"stack.settings":         {"viewer", stack.Settings},
	"stack.settings.write":   {"admin", stack.WriteSettings},
	"stack.sessions":         {"viewer", sites.Sessions},
	"stack.sessions.write":   {"admin", sites.WriteSessions},
	"stack.memory":           {"viewer", memory.Estimate},
	"stack.extensions":       {"viewer", stack.Extensions},
	"stack.extensions.write": {"admin", stack.SetExtensions},
	"stack.composer.upgrade": {"admin", stack.UpgradeComposer},
	"stack.install":          {"admin", stack.Install},
	"stack.upgrade":          {"admin", stack.Upgrade},
	"stack.remove":           {"admin", stack.Remove},
}

func run(request *protocol.Request) (any, error) {
	h, ok := handlers[request.Operation.Type]
	if !ok {
		return nil, fmt.Errorf("%s not implemented on %s", request.Operation.Type, system.Platform)
	}
	if slices.Index(roles, request.Identity.Role) < slices.Index(roles, h.role) {
		return nil, fmt.Errorf("%s requires the %s role", request.Operation.Type, h.role)
	}
	return h.run(request)
}

type Agent struct {
	validator *protocol.Validator
	audit     *audit.Log
}

func New(validator *protocol.Validator, auditLog *audit.Log) *Agent {
	return &Agent{validator: validator, audit: auditLog}
}

func (a *Agent) Serve(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go a.serveConn(conn)
	}
}

// serveConn gestisce più richieste in parallelo sulla stessa connessione: le
// risposte possono arrivare in ordine diverso e si abbinano tramite id.
func (a *Agent) serveConn(conn net.Conn) {
	defer conn.Close()
	var pending sync.WaitGroup
	defer pending.Wait()
	var writeMu sync.Mutex
	respond := func(response protocol.Response) {
		frame, err := protocol.EncodeFrame(response)
		if err != nil {
			log.Printf("cannot encode response %s: %v", response.ID, err)
			frame, err = protocol.EncodeFrame(internalError(response.ID))
			if err != nil {
				return
			}
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := conn.Write(frame); err != nil {
			log.Printf("cannot write response %s: %v", response.ID, err)
		}
	}

	reader := bufio.NewReader(conn)
	for {
		payload, err := protocol.ReadFrame(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				log.Printf("closing connection: %v", err)
			}
			return
		}
		request, err := a.validator.Parse(payload)
		if errors.Is(err, protocol.ErrInvalidJSON) {
			log.Printf("closing connection: %v", err)
			return
		}
		// anche se la richiesta è rifiutata: altrimenti chi scrive resta bloccato
		if request.HasContent() {
			content, err := protocol.ReadFrame(reader)
			if err != nil {
				log.Printf("closing connection: %v", err)
				return
			}
			request.Content = content
		}
		if err != nil {
			respond(protocol.Response{ID: "unknown", Error: fmt.Sprintf("invalid request: %v", err)})
			continue
		}
		if request.IsSession() {
			pending.Wait() // le altre risposte non devono finire in mezzo
			response := a.handle(request)
			session, ok := response.Result.(*sites.Terminal)
			if ok {
				response.Result = json.RawMessage("null")
			}
			respond(response)
			if ok {
				session.Serve(reader, conn)
			}
			return
		}
		pending.Add(1)
		go func() {
			defer pending.Done()
			respond(a.handle(request))
		}()
	}
}

func (a *Agent) handle(request *protocol.Request) (response protocol.Response) {
	// un bug in una singola operazione non deve fermare tutto l'agent
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic handling %s: %v\n%s", request.Operation.Type, r, debug.Stack())
			response = internalError(request.ID)
		}
	}()

	result, err := run(request)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	// il pannello le ripete di continuo: riempirebbero il registro
	repeated := request.Operation.Type == "site.stats.live" || request.Operation.Type == "site.stats.usage" ||
		request.Operation.Type == "site.cache.stats"
	if err != nil || !repeated {
		if auditErr := a.audit.Record(request, failure); auditErr != nil {
			log.Printf("cannot write audit log: %v", auditErr)
			return internalError(request.ID)
		}
	}
	if err != nil {
		return protocol.Response{ID: request.ID, Error: failure}
	}
	if result == nil {
		result = json.RawMessage("null") // omitempty toglierebbe il campo
	}
	return protocol.Response{ID: request.ID, OK: true, Result: result}
}

func internalError(id string) protocol.Response {
	return protocol.Response{ID: id, Error: "internal agent error"}
}
