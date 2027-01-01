package api

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"nyra/server/internal/agentclient"
)

// agentRoute inoltra una richiesta HTTP a un'operazione dell'agent. I valori
// li valida l'agent, con lo schema di @nyra/protocol: qui si decide solo quali
// campi passano.
type agentRoute struct {
	role      string
	operation string
	fields    []string // dal corpo JSON per i POST, dall'URL per i GET
	result    bool     // false: risponde {"ok":true} al posto del risultato
	bodyLimit int64
	panel     bool // aggiunge le porte del pannello, che il firewall non deve chiudere
}

var siteFields = []string{"domain", "aliases", "kind", "phpVersion", "proxyPort", "nodeVersion", "startCommand", "engine", "publicDir", "rewrite", "worker", "ssl"}

var agentRoutes = map[string]agentRoute{
	"POST /api/system/service-restart": {role: "operator", operation: "service.restart", fields: []string{"service"}},

	"GET /api/files/list":            {role: "viewer", operation: "fs.list", fields: []string{"path"}, result: true},
	"POST /api/files/mkdir":          {role: "operator", operation: "fs.mkdir", fields: []string{"path", "name"}},
	"POST /api/files/rename":         {role: "operator", operation: "fs.rename", fields: []string{"path", "newName"}},
	"POST /api/files/delete":         {role: "operator", operation: "fs.delete", fields: []string{"path", "recursive"}, result: true},
	"POST /api/files/copy":           {role: "operator", operation: "fs.copy", fields: []string{"source", "destinationDir"}},
	"POST /api/files/move":           {role: "operator", operation: "fs.move", fields: []string{"source", "destinationDir"}},
	"POST /api/files/extract":        {role: "operator", operation: "fs.extract", fields: []string{"path", "overwrite"}, result: true},
	"POST /api/files/compress":       {role: "operator", operation: "fs.compress", fields: []string{"path", "names", "name", "format"}, result: true},
	"GET /api/files/size":            {role: "viewer", operation: "fs.size", fields: []string{"path"}, result: true},
	"POST /api/files/permissions":    {role: "operator", operation: "fs.permissions", fields: []string{"path", "names", "folderMode", "fileMode", "owner", "group", "recursive"}, result: true},
	"GET /api/files/accounts":        {role: "admin", operation: "fs.accounts", fields: []string{"path"}, result: true},
	"POST /api/files/trash":          {role: "operator", operation: "fs.trash", fields: []string{"path"}},
	"GET /api/files/trash":           {role: "operator", operation: "fs.trash.list", result: true},
	"POST /api/files/trash/restore":  {role: "operator", operation: "fs.trash.restore", fields: []string{"id", "onConflict"}, result: true},
	"POST /api/files/trash/delete":   {role: "operator", operation: "fs.trash.delete", fields: []string{"ids"}, result: true},
	"POST /api/files/trash/settings": {role: "admin", operation: "fs.trash.settings", fields: []string{"days"}},
	"GET /api/files/job/{jobId}":     {role: "operator", operation: "fs.job", fields: []string{"jobId"}, result: true},
	"POST /api/files/upload":         {role: "operator", operation: "fs.write", fields: []string{"path", "name", "contentBase64"}, bodyLimit: 8 << 20},

	"POST /api/apps/apply":           {role: "admin", operation: "pkg.apply", fields: []string{"appId", "action"}, result: true},
	"GET /api/apps/job/{jobId}":      {role: "viewer", operation: "pkg.job", fields: []string{"jobId"}, result: true},
	"POST /api/apps/service-restart": {role: "operator", operation: "pkg.service.restart", fields: []string{"appId"}},

	"GET /api/stack":             {role: "viewer", operation: "stack.list", result: true},
	"GET /api/stack/versions":    {role: "viewer", operation: "stack.versions", fields: []string{"app"}, result: true},
	"GET /api/stack/job/{jobId}": {role: "viewer", operation: "stack.job", fields: []string{"jobId"}, result: true},
	"POST /api/stack/check":      {role: "operator", operation: "stack.check"},
	"POST /api/stack/composer":   {role: "admin", operation: "stack.composer.upgrade", result: true},
	"POST /api/stack/service":    {role: "operator", operation: "stack.service", fields: []string{"app", "series", "action"}},
	"POST /api/stack/install":    {role: "admin", operation: "stack.install", fields: []string{"app", "version"}, result: true},
	"POST /api/stack/upgrade":    {role: "admin", operation: "stack.upgrade", fields: []string{"app", "version", "copyData"}, result: true},
	"POST /api/stack/remove":     {role: "admin", operation: "stack.remove", fields: []string{"app", "series", "deleteData"}, result: true},

	"GET /api/stack/status":      {role: "viewer", operation: "stack.status", fields: []string{"app", "series"}, result: true},
	"GET /api/stack/logs":        {role: "operator", operation: "stack.logs", fields: []string{"app", "series", "source", "tail"}, result: true},
	"GET /api/stack/extensions":  {role: "viewer", operation: "stack.extensions", fields: []string{"app", "series"}, result: true},
	"POST /api/stack/extensions": {role: "admin", operation: "stack.extensions.write", fields: []string{"app", "series", "extensions"}, result: true},
	"GET /api/stack/settings":    {role: "viewer", operation: "stack.settings", fields: []string{"app", "series"}, result: true},
	"POST /api/stack/settings":   {role: "admin", operation: "stack.settings.write", fields: []string{"app", "series", "values", "version"}, result: true},
	"GET /api/stack/sessions":    {role: "viewer", operation: "stack.sessions", fields: []string{"app", "series"}, result: true},
	"POST /api/stack/sessions":   {role: "admin", operation: "stack.sessions.write", fields: []string{"app", "series", "store", "redis"}, result: true},
	"GET /api/stack/memory":      {role: "viewer", operation: "stack.memory", result: true},
	"POST /api/stack/memory":     {role: "viewer", operation: "stack.memory", fields: []string{"app", "series", "values"}, result: true}, // con valori da provare: non cambia niente
	"GET /api/stack/config":      {role: "admin", operation: "stack.config.read", fields: []string{"app", "series"}, result: true},       // redis.conf contiene la password
	"POST /api/stack/config":     {role: "admin", operation: "stack.config.write", fields: []string{"app", "series", "name", "content", "version"}, result: true, bodyLimit: 4 << 20},

	"GET /api/firewall":              {role: "viewer", operation: "firewall.status", result: true, panel: true},
	"GET /api/firewall/job/{jobId}":  {role: "viewer", operation: "firewall.job", fields: []string{"jobId"}, result: true},
	"POST /api/firewall/install":     {role: "admin", operation: "firewall.install", result: true},
	"POST /api/firewall/enable":      {role: "admin", operation: "firewall.enable", panel: true},
	"POST /api/firewall/disable":     {role: "admin", operation: "firewall.disable", panel: true},
	"POST /api/firewall/rule-add":    {role: "admin", operation: "firewall.rule.add", fields: []string{"action", "protocol", "ports", "source", "comment"}, panel: true},
	"POST /api/firewall/rule-remove": {role: "admin", operation: "firewall.rule.remove", fields: []string{"id"}, panel: true},
	"POST /api/firewall/docker":      {role: "admin", operation: "firewall.docker", fields: []string{"enabled"}, panel: true},
	"POST /api/firewall/confirm":     {role: "admin", operation: "firewall.confirm"},
	"POST /api/firewall/cancel":      {role: "admin", operation: "firewall.cancel"},

	"GET /api/nyra/update":                {role: "viewer", operation: "nyra.update", result: true},
	"GET /api/nyra/update/job/{jobId}":    {role: "viewer", operation: "nyra.update.job", fields: []string{"jobId"}, result: true},
	"POST /api/nyra/update/check":         {role: "admin", operation: "nyra.update.check", result: true},
	"POST /api/nyra/update/install":       {role: "admin", operation: "nyra.update.install", result: true},
	"GET /api/system/updates":             {role: "viewer", operation: "system.updates", result: true},
	"GET /api/system/updates/job/{jobId}": {role: "viewer", operation: "system.updates.job", fields: []string{"jobId"}, result: true},
	"POST /api/system/updates/check":      {role: "admin", operation: "system.updates.check", result: true},
	"POST /api/system/updates/install":    {role: "admin", operation: "system.updates.install", result: true},
	"POST /api/system/reboot":             {role: "admin", operation: "system.reboot"},

	"GET /api/db/instances":              {role: "viewer", operation: "db.instances", result: true},
	"POST /api/db/databases/create":      {role: "admin", operation: "db.database.create", fields: []string{"instanceId", "name", "username", "password"}},
	"POST /api/db/databases/delete":      {role: "admin", operation: "db.database.delete", fields: []string{"instanceId", "name", "backup"}, result: true},
	"POST /api/db/users/create":          {role: "admin", operation: "db.user.create", fields: []string{"instanceId", "username", "password", "databases"}},
	"POST /api/db/users/update":          {role: "admin", operation: "db.user.update", fields: []string{"instanceId", "username", "password", "databases"}},
	"POST /api/db/users/delete":          {role: "admin", operation: "db.user.delete", fields: []string{"instanceId", "username"}},
	"GET /api/db/backups":                {role: "viewer", operation: "db.backup.list", result: true},
	"POST /api/db/backups/create":        {role: "operator", operation: "db.backup.create", fields: []string{"instanceId", "database"}, result: true},
	"POST /api/db/backups/restore":       {role: "admin", operation: "db.backup.restore", fields: []string{"id", "instanceId"}, result: true},
	"POST /api/db/backups/delete":        {role: "admin", operation: "db.backup.delete", fields: []string{"id", "remote"}},
	"POST /api/db/backups/schedule":      {role: "admin", operation: "db.backup.schedule", fields: []string{"instanceId", "enabled", "hour", "keep"}},
	"POST /api/db/backups/fetch":         {role: "admin", operation: "db.backup.fetch", fields: []string{"id"}, result: true},
	"GET /api/db/backups/job/{jobId}":    {role: "viewer", operation: "db.backup.job", fields: []string{"jobId"}, result: true},
	"POST /api/db/backups/remote":        {role: "admin", operation: "db.backup.remote.set", fields: []string{"kind", "folder", "keep", "endpoint", "region", "bucket", "accessKey", "secretKey", "host", "port", "username", "auth", "password", "hostKey"}, result: true},
	"POST /api/db/backups/remote/remove": {role: "admin", operation: "db.backup.remote.remove"},
	"POST /api/db/backups/remote/key":    {role: "admin", operation: "db.backup.remote.key", result: true},
	"POST /api/db/backups/remote/sync":   {role: "operator", operation: "db.backup.remote.sync", result: true},

	"GET /api/docker":                    {role: "viewer", operation: "docker.info", result: true},
	"GET /api/docker/stats":              {role: "viewer", operation: "docker.stats", result: true},
	"GET /api/docker/job/{jobId}":        {role: "viewer", operation: "docker.job", fields: []string{"jobId"}, result: true},
	"GET /api/docker/containers":         {role: "viewer", operation: "docker.container.list", result: true},
	"GET /api/docker/containers/logs":    {role: "viewer", operation: "docker.container.logs", fields: []string{"id", "tail"}, result: true},
	"POST /api/docker/containers/action": {role: "operator", operation: "docker.container.action", fields: []string{"id", "action"}}, // "remove" solo admin: lo verifica l'agent
	"GET /api/docker/images":             {role: "viewer", operation: "docker.image.list", result: true},
	"POST /api/docker/images/pull":       {role: "operator", operation: "docker.image.pull", fields: []string{"reference"}, result: true},
	"POST /api/docker/images/remove":     {role: "admin", operation: "docker.image.remove", fields: []string{"reference"}},
	"GET /api/docker/networks":           {role: "viewer", operation: "docker.network.list", result: true},
	"POST /api/docker/networks/create":   {role: "operator", operation: "docker.network.create", fields: []string{"name"}},
	"POST /api/docker/networks/remove":   {role: "admin", operation: "docker.network.remove", fields: []string{"name"}},
	"GET /api/docker/volumes":            {role: "viewer", operation: "docker.volume.list", result: true},
	"POST /api/docker/volumes/create":    {role: "operator", operation: "docker.volume.create", fields: []string{"name"}},
	"POST /api/docker/volumes/remove":    {role: "admin", operation: "docker.volume.remove", fields: []string{"name"}},
	"GET /api/docker/compose":            {role: "viewer", operation: "docker.compose.list", result: true},
	"GET /api/docker/compose/file":       {role: "operator", operation: "docker.compose.read", fields: []string{"name"}, result: true}, // contiene spesso password
	"POST /api/docker/compose/file":      {role: "admin", operation: "docker.compose.write", fields: []string{"name", "content"}},
	"POST /api/docker/compose/delete":    {role: "admin", operation: "docker.compose.delete", fields: []string{"name"}},
	"POST /api/docker/compose/action":    {role: "operator", operation: "docker.compose.action", fields: []string{"name", "action"}, result: true},

	"GET /api/sites":               {role: "viewer", operation: "site.list", result: true},
	"GET /api/sites/job/{jobId}":   {role: "viewer", operation: "site.job", fields: []string{"jobId"}, result: true},
	"POST /api/sites/create":       {role: "admin", operation: "site.create", fields: siteFields, result: true},
	"POST /api/sites/update":       {role: "admin", operation: "site.update", fields: siteFields, result: true},
	"POST /api/sites/toggle":       {role: "operator", operation: "site.toggle", fields: []string{"domain", "enabled"}, result: true},
	"POST /api/sites/restart":      {role: "operator", operation: "site.app.restart", fields: []string{"domain"}, result: true},
	"GET /api/sites/logs":          {role: "viewer", operation: "site.app.logs", fields: []string{"domain", "tail"}, result: true},
	"GET /api/sites/app":           {role: "viewer", operation: "site.app.status", fields: []string{"domain"}, result: true},
	"GET /api/sites/app/settings":  {role: "admin", operation: "site.app.read", fields: []string{"domain"}, result: true}, // contiene password
	"POST /api/sites/app/settings": {role: "admin", operation: "site.app.write", fields: []string{"domain", "simpleRestart", "memoryMb", "env"}, result: true, bodyLimit: 8 << 20},
	"POST /api/sites/app/power":    {role: "operator", operation: "site.app.power", fields: []string{"domain", "running"}, result: true},
	"POST /api/sites/app/prepare":  {role: "admin", operation: "site.app.prepare", fields: []string{"domain", "install", "build", "startCommand"}, result: true},
	"POST /api/sites/ssl-issue":    {role: "admin", operation: "site.ssl.issue", fields: []string{"domain", "email"}, result: true},
	"POST /api/sites/delete":       {role: "admin", operation: "site.delete", fields: []string{"domain", "deleteFiles"}, result: true},

	"GET /api/sites/web-logs":          {role: "viewer", operation: "site.logs", fields: []string{"domain", "source", "tail"}, result: true},
	"GET /api/sites/config":            {role: "admin", operation: "site.config.read", fields: []string{"domain"}, result: true},
	"POST /api/sites/config":           {role: "admin", operation: "site.config.write", fields: []string{"domain", "name", "content"}, result: true, bodyLimit: 4 << 20},
	"GET /api/sites/php":               {role: "viewer", operation: "site.php.read", fields: []string{"domain"}, result: true},
	"GET /api/sites/waf":               {role: "viewer", operation: "site.waf.read", fields: []string{"domain"}, result: true},
	"POST /api/sites/waf":              {role: "admin", operation: "site.waf.write", fields: []string{"domain", "settings"}, result: true},
	"POST /api/sites/php":              {role: "admin", operation: "site.php.write", fields: []string{"domain", "settings"}, result: true},
	"GET /api/sites/cache":             {role: "viewer", operation: "site.cache.read", fields: []string{"domain"}, result: true},
	"POST /api/sites/cache":            {role: "admin", operation: "site.cache.write", fields: []string{"domain", "enabled"}, result: true},
	"GET /api/sites/cache/stats":       {role: "viewer", operation: "site.cache.stats", fields: []string{"domain", "range"}, result: true},
	"POST /api/sites/cache/browser":    {role: "admin", operation: "site.cache.browser", fields: []string{"domain", "enabled"}, result: true},
	"POST /api/sites/cache/rules":      {role: "admin", operation: "site.cache.rules", fields: []string{"domain", "rules"}, result: true},
	"POST /api/sites/cache/clear":      {role: "operator", operation: "site.cache.clear", fields: []string{"domain"}, result: true},
	"GET /api/sites/ssh":               {role: "viewer", operation: "site.ssh.get", fields: []string{"domain"}, result: true},
	"POST /api/sites/ssh/key-add":      {role: "admin", operation: "site.ssh.key.add", fields: []string{"domain", "name", "publicKey"}, result: true},
	"GET /api/sites/sftp":              {role: "viewer", operation: "site.sftp.list", fields: []string{"domain"}, result: true},
	"POST /api/sites/sftp/create":      {role: "admin", operation: "site.sftp.create", fields: []string{"domain", "username", "folder", "ftps", "password", "publicKey", "generateKey"}, result: true},
	"POST /api/sites/sftp/update":      {role: "admin", operation: "site.sftp.update", fields: []string{"domain", "username", "folder", "enabled", "ftps", "password", "publicKey", "generateKey"}, result: true},
	"POST /api/sites/sftp/delete":      {role: "admin", operation: "site.sftp.delete", fields: []string{"domain", "username"}},
	"POST /api/sites/ftps/install":     {role: "admin", operation: "site.ftps.install", result: true},
	"POST /api/sites/ftps/certificate": {role: "admin", operation: "site.ftps.certificate", fields: []string{"domain"}},
	"POST /api/sites/ssh/key-remove":   {role: "admin", operation: "site.ssh.key.remove", fields: []string{"domain", "fingerprint"}},

	"GET /api/sites/git":                {role: "viewer", operation: "site.git.get", fields: []string{"domain"}, result: true},
	"GET /api/sites/git/job/{jobId}":    {role: "viewer", operation: "site.git.deployment", fields: []string{"jobId"}, result: true},
	"POST /api/sites/git/install":       {role: "admin", operation: "site.git.install", result: true},
	"POST /api/sites/git/key":           {role: "admin", operation: "site.git.key.create", result: true},
	"POST /api/sites/git/refs":          {role: "admin", operation: "site.git.refs", fields: []string{"url", "auth", "username", "token", "keyId", "domain", "id"}, result: true},
	"POST /api/sites/git/save":          {role: "admin", operation: "site.git.save", fields: []string{"domain", "id", "source", "url", "auth", "username", "token", "keyId", "branch", "path", "mode", "script", "ignoredPaths", "deploy"}, result: true},
	"POST /api/sites/git/remove":        {role: "admin", operation: "site.git.remove", fields: []string{"domain", "id"}},
	"POST /api/sites/git/deploy":        {role: "operator", operation: "site.git.deploy", fields: []string{"domain", "id", "commit"}, result: true},
	"POST /api/sites/git/fetch":         {role: "operator", operation: "site.git.fetch", fields: []string{"domain", "id"}, result: true},
	"POST /api/sites/git/cancel":        {role: "operator", operation: "site.git.cancel", fields: []string{"jobId"}},
	"POST /api/sites/git/webhook-reset": {role: "admin", operation: "site.git.webhook.reset", fields: []string{"domain", "id"}},

	"GET /api/sites/composer":             {role: "viewer", operation: "site.composer.get", fields: []string{"domain"}, result: true},
	"POST /api/sites/composer":            {role: "admin", operation: "site.composer.run", fields: []string{"domain", "path", "action", "dev"}, result: true},
	"GET /api/sites/composer/job/{jobId}": {role: "viewer", operation: "site.composer.job", fields: []string{"jobId"}, result: true},

	"GET /api/sites/laravel":              {role: "viewer", operation: "site.laravel.get", fields: []string{"domain"}, result: true},
	"POST /api/sites/laravel":             {role: "admin", operation: "site.laravel.write", fields: []string{"domain", "scheduler", "queue"}, result: true},
	"GET /api/sites/laravel/job/{jobId}":  {role: "admin", operation: "site.laravel.job", fields: []string{"jobId"}, result: true},
	"POST /api/sites/laravel/run":         {role: "admin", operation: "site.laravel.run", fields: []string{"domain", "task", "command"}, result: true},
	"POST /api/sites/laravel/cancel":      {role: "admin", operation: "site.laravel.cancel", fields: []string{"jobId"}},
	"GET /api/sites/laravel/commands":     {role: "admin", operation: "site.laravel.commands", fields: []string{"domain"}, result: true},
	"GET /api/sites/laravel/schedule":     {role: "operator", operation: "site.laravel.schedule", fields: []string{"domain"}, result: true},
	"GET /api/sites/laravel/failed":       {role: "operator", operation: "site.laravel.failed", fields: []string{"domain"}, result: true},
	"POST /api/sites/laravel/failed":      {role: "operator", operation: "site.laravel.failed.run", fields: []string{"domain", "action", "ids"}},
	"POST /api/sites/laravel/maintenance": {role: "operator", operation: "site.laravel.maintenance", fields: []string{"domain", "enabled"}},
	"GET /api/sites/laravel/env":          {role: "admin", operation: "site.laravel.env.read", fields: []string{"domain"}, result: true},
	"POST /api/sites/laravel/env":         {role: "admin", operation: "site.laravel.env.write", fields: []string{"domain", "content", "revision"}, bodyLimit: 600 << 10, result: true},
	"GET /api/sites/laravel/logs":         {role: "viewer", operation: "site.laravel.logs", fields: []string{"domain", "source", "file", "tail"}, result: true},

	"GET /api/sites/wordpress/list":         {role: "viewer", operation: "site.wordpress.list", result: true},
	"GET /api/sites/wordpress":              {role: "viewer", operation: "site.wordpress.get", fields: []string{"domain"}, result: true},
	"POST /api/sites/wordpress/refresh":     {role: "operator", operation: "site.wordpress.get", fields: []string{"domain", "refresh"}, result: true},
	"GET /api/sites/wordpress/logs":         {role: "admin", operation: "site.wordpress.logs", fields: []string{"domain", "tail"}, result: true},
	"GET /api/sites/wordpress/job/{jobId}":  {role: "operator", operation: "site.wordpress.job", fields: []string{"jobId"}, result: true},
	"POST /api/sites/wordpress/cancel":      {role: "admin", operation: "site.wordpress.cancel", fields: []string{"jobId"}, result: true},
	"POST /api/sites/wordpress/install":     {role: "admin", operation: "site.wordpress.install", fields: []string{"domain", "instanceId", "title", "username", "password", "email", "locale"}, result: true},
	"POST /api/sites/wordpress/run":         {role: "admin", operation: "site.wordpress.run", fields: []string{"domain", "command"}, result: true},
	"POST /api/sites/wordpress/update":      {role: "operator", operation: "site.wordpress.update", fields: []string{"domain", "core", "plugins", "themes", "point", "check"}, result: true},
	"GET /api/sites/wordpress/search":       {role: "admin", operation: "site.wordpress.search", fields: []string{"domain", "kind", "query"}, result: true},
	"POST /api/sites/wordpress/extension":   {role: "admin", operation: "site.wordpress.extension", fields: []string{"domain", "kind", "action", "slugs", "activate"}, result: true},
	"POST /api/sites/wordpress/settings":    {role: "admin", operation: "site.wordpress.settings", fields: []string{"domain", "indexing", "cron", "debug", "auto"}, result: true},
	"POST /api/sites/wordpress/maintenance": {role: "operator", operation: "site.wordpress.maintenance", fields: []string{"domain", "enabled"}, result: true},
	"POST /api/sites/wordpress/login":       {role: "admin", operation: "site.wordpress.login", fields: []string{"domain", "user"}, result: true},
	"POST /api/sites/wordpress/password":    {role: "admin", operation: "site.wordpress.password", fields: []string{"domain", "user", "password"}, result: true},
	"POST /api/sites/wordpress/security":    {role: "admin", operation: "site.wordpress.security", fields: []string{"domain", "apply", "revert"}, result: true},
	"POST /api/sites/wordpress/protect":     {role: "admin", operation: "site.wordpress.protect", fields: []string{"domain", "username", "password"}, result: true},
	"POST /api/sites/wordpress/point":       {role: "operator", operation: "site.wordpress.point", fields: []string{"domain", "action", "id"}, result: true},
	"POST /api/sites/wordpress/copy":        {role: "admin", operation: "site.wordpress.copy", fields: []string{"domain", "target", "create", "files", "database"}, result: true},
	"POST /api/sites/wordpress/move":        {role: "admin", operation: "site.wordpress.move", fields: []string{"domain", "url"}, result: true},
	"POST /api/sites/wordpress/verify":      {role: "operator", operation: "site.wordpress.verify", fields: []string{"domain", "repair"}, result: true},

	"GET /api/sites/cron":         {role: "viewer", operation: "site.cron.list", fields: []string{"domain"}, result: true},
	"POST /api/sites/cron":        {role: "admin", operation: "site.cron.save", fields: []string{"domain", "id", "name", "schedule", "command", "enabled"}, result: true},
	"POST /api/sites/cron/delete": {role: "admin", operation: "site.cron.delete", fields: []string{"domain", "id"}, result: true},
	"POST /api/sites/cron/run":    {role: "operator", operation: "site.cron.run", fields: []string{"domain", "id", "running"}},
	"GET /api/sites/cron/logs":    {role: "operator", operation: "site.cron.logs", fields: []string{"domain", "id", "tail"}, result: true},

	"GET /api/sites/stats/live":    {role: "viewer", operation: "site.stats.live", fields: []string{"domain"}, result: true},
	"GET /api/sites/stats/usage":   {role: "viewer", operation: "site.stats.usage", result: true},
	"GET /api/sites/stats/history": {role: "viewer", operation: "site.stats.history", fields: []string{"domain", "range"}, result: true},

	"POST /api/sites/databases/link":   {role: "admin", operation: "site.database.link", fields: []string{"domain", "instanceId", "name"}},
	"POST /api/sites/databases/unlink": {role: "admin", operation: "site.database.unlink", fields: []string{"domain", "instanceId", "name"}},
}

func (s *server) forward(route agentRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]any{}
		if r.Method == http.MethodPost {
			body, ok := readObject(w, r, max(route.bodyLimit, defaultBodyLimit))
			if !ok {
				return
			}
			for _, field := range route.fields {
				if value, ok := body[field]; ok {
					payload[field] = value
				}
			}
		} else {
			query := r.URL.Query()
			for _, field := range route.fields {
				if value := r.PathValue(field); value != "" {
					payload[field] = value
				} else if query.Has(field) {
					payload[field] = query.Get(field)
				}
			}
			// l'unico parametro numerico negli URL
			if tail, ok := payload["tail"].(string); ok {
				lines, err := strconv.Atoi(tail)
				if err != nil {
					fail(w, http.StatusBadRequest, "tail deve essere un numero")
					return
				}
				payload["tail"] = lines
			}
		}

		if route.panel {
			payload["panelPorts"] = s.panelPorts
		}

		result, ok := s.runOperation(w, r, route.operation, payload)
		if !ok {
			return
		}
		if route.result {
			reply(w, result)
		} else {
			reply(w, map[string]bool{"ok": true})
		}
	}
}

// runOperation, se fallisce, ha già inviato la risposta di errore.
func (s *server) runOperation(w http.ResponseWriter, r *http.Request, operation string, payload map[string]any) (json.RawMessage, bool) {
	result, err := agentclient.Send(r.Context(), identity(r), operation, payload)
	return s.agentResult(w, r, result, err)
}

func identity(r *http.Request) agentclient.Identity {
	user := currentUser(r)
	return agentclient.Identity{UserID: user.ID, Username: user.Username, Role: user.Role}
}

func (s *server) agentResult(w http.ResponseWriter, r *http.Request, result json.RawMessage, err error) (json.RawMessage, bool) {
	if err == nil {
		return result, true
	}
	var refused *agentclient.OperationError
	switch {
	case errors.As(err, &refused) && refused.Invalid:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		fail(w, http.StatusBadRequest, "dati non validi")
	case errors.As(err, &refused):
		message := refused.Message
		if message == "" {
			message = "operation failed"
		}
		fail(w, http.StatusBadRequest, message)
	case errors.Is(err, agentclient.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, err.Error())
	case r.Context().Err() != nil: // il browser ha annullato la richiesta
	default:
		log.Printf("%s %s: agent: %v", r.Method, r.URL.Path, err)
		fail(w, http.StatusBadGateway, "il system agent non risponde")
	}
	return nil, false
}

// Generato da catalog.ts: `npm run schema -w @nyra/protocol`.
//
//go:embed catalog.json
var catalog []byte

func (s *server) apps(w http.ResponseWriter, r *http.Request) {
	result, ok := s.runOperation(w, r, "pkg.status", map[string]any{})
	if !ok {
		return
	}
	var status map[string]json.RawMessage
	if err := json.Unmarshal(result, &status); err != nil {
		internalError(w, r, err)
		return
	}
	status["catalog"] = catalog
	reply(w, status)
}

// downloadBackup e download chiedono il file all'agent un blocco alla volta: può
// essere molto più grande di un frame e della memoria.
func (s *server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	name := strings.NewReplacer("@", "-", "/", "_").Replace(id)
	s.stream(w, r, "db.backup.read", map[string]any{"id": id}, name, "application/gzip")
}

func (s *server) download(w http.ResponseWriter, r *http.Request) {
	s.stream(w, r, "fs.read", map[string]any{"path": r.URL.Query().Get("path")}, "", "application/octet-stream")
}

// downloadCA dà il file da installare sui dispositivi. Con questo tipo i telefoni
// lo riconoscono come certificato.
func (s *server) downloadCA(w http.ResponseWriter, r *http.Request) {
	result, ok := s.runOperation(w, r, "site.ca", map[string]any{})
	if !ok {
		return
	}
	var ca struct {
		Certificate string `json:"certificate"`
	}
	if err := json.Unmarshal(result, &ca); err != nil {
		internalError(w, r, err)
		return
	}
	attachment(w, "nyra-ca.crt", "application/x-x509-ca-cert", int64(len(ca.Certificate)))
	io.WriteString(w, ca.Certificate)
}

// stream prende il nome dall'agent se name è vuoto.
func (s *server) stream(w http.ResponseWriter, r *http.Request, operation string, payload map[string]any, name, contentType string) {
	var sent, size int64
	for first := true; first || sent < size; first = false {
		payload["offset"] = sent
		var result json.RawMessage
		if first {
			var ok bool
			if result, ok = s.runOperation(w, r, operation, payload); !ok {
				return
			}
		} else {
			var err error
			result, err = agentclient.Send(r.Context(), identity(r), operation, payload)
			if err != nil {
				log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
				panic(http.ErrAbortHandler) // il browser deve vedere un download interrotto
			}
		}
		var chunk struct {
			Name      string `json:"name"`
			SizeBytes int64  `json:"sizeBytes"`
			Content   []byte `json:"contentBase64"`
		}
		if err := json.Unmarshal(result, &chunk); err != nil {
			if first {
				internalError(w, r, err)
				return
			}
			panic(http.ErrAbortHandler)
		}
		if first {
			// vale la dimensione iniziale: un log può crescere nel frattempo
			size = chunk.SizeBytes
			if name == "" {
				name = chunk.Name
			}
			attachment(w, name, contentType, size)
		}
		content := chunk.Content[:min(int64(len(chunk.Content)), size-sent)]
		if len(content) == 0 && sent < size { // il file si è accorciato
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(content); err != nil {
			return // il browser ha annullato
		}
		sent += int64(len(content))
	}
}

const (
	uploadPath = "/api/files/upload"
	// uploadBlockBytes: il blocco sta in memoria e deve entrare in un frame
	uploadBlockBytes = 5 << 20
)

// uploadTarget legge dall'URL dove va il file; folder sono le sottocartelle, separate da "/".
func uploadTarget(r *http.Request) map[string]any {
	query := r.URL.Query()
	payload := map[string]any{"path": query.Get("path"), "uploadId": query.Get("id")}
	if folder := query.Get("folder"); folder != "" {
		payload["folder"] = strings.Split(folder, "/")
	}
	return payload
}

// uploadBlock riceve un blocco di un file: il corpo è il contenuto, senza codifica.
func (s *server) uploadBlock(w http.ResponseWriter, r *http.Request) {
	query, payload := r.URL.Query(), uploadTarget(r)
	if name := query.Get("name"); name != "" {
		payload["name"] = name
	}
	for field, parameter := range map[string]string{"offset": "offset", "sizeBytes": "size"} {
		value, err := strconv.ParseInt(query.Get(parameter), 10, 64)
		if err != nil {
			fail(w, http.StatusBadRequest, parameter+" deve essere un numero")
			return
		}
		payload[field] = value
	}
	// con la dimensione nota si evita di riallocare il buffer man mano che cresce
	body := bytes.NewBuffer(make([]byte, 0, min(max(r.ContentLength, 0), uploadBlockBytes)+bytes.MinRead))
	if _, err := body.ReadFrom(http.MaxBytesReader(w, r.Body, uploadBlockBytes)); err != nil {
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "blocco troppo grande")
		} else {
			fail(w, http.StatusRequestTimeout, "blocco interrotto")
		}
		return
	}
	result, err := agentclient.SendContent(r.Context(), identity(r), "fs.upload", payload, body.Bytes())
	if _, ok := s.agentResult(w, r, result, err); ok {
		reply(w, map[string]bool{"ok": true})
	}
}

func (s *server) uploadCancel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.runOperation(w, r, "fs.upload.cancel", uploadTarget(r)); ok {
		reply(w, map[string]bool{"ok": true})
	}
}

func attachment(w http.ResponseWriter, name, contentType string, size int64) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Disposition",
		"attachment; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(name), "+", "%20"))
}
