package stack

import (
	"bytes"
	"cmp"
	"compress/bzip2"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// Su RHEL e le sue copie i pacchetti sono .rpm. Come per i .deb si estraggono
// senza installarli. L'elenco dice cosa scaricare; che cosa è autentico lo dice
// rpm, con un archivio di chiavi che contiene solo quella del produttore.

// rpmPackage è un pacchetto elencato da un repository rpm.
type rpmPackage struct {
	name, arch       string
	version, release string
	url              string
	built            int64 // secondi dal 1970
	provides         []string
	requires         []string
}

// full è la versione come la scrive rpm, senza epoch: "1.30.9-1.el9.ngx".
func (p rpmPackage) full() string { return p.version + "-" + p.release }

// id è ciò che rpm deve rispondere per il file scaricato.
func (p rpmPackage) id() string { return p.name + "-" + p.full() + "." + p.arch }

const maxRPMIndexBytes = 1 << 30

func rpmArch() string {
	return map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
}

var rpmPrimary = regexp.MustCompile(`href="(repodata/[^"]*primary\.xml\.(\w+))"`)

// rpmIndex legge i pacchetti dei repository di from. Uno che non esiste è vuoto.
func rpmIndex(from source) ([]rpmPackage, error) {
	out := []rpmPackage{}
	for _, url := range append([]string{from.url}, from.also...) {
		list, err := rpmRepository(url)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	if from.keep != nil {
		out = slices.DeleteFunc(out, func(p rpmPackage) bool { return !from.keep(p) })
	}
	return out, nil
}

func rpmRepository(url string) ([]rpmPackage, error) {
	description, err := fetch(url + "/repodata/repomd.xml")
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	match := rpmPrimary.FindSubmatch(description)
	if match == nil {
		return nil, fmt.Errorf("elenco dei pacchetti non riconosciuto: %s", url)
	}
	body, err := fetch(url + "/" + string(match[1]))
	if err != nil {
		return nil, err
	}
	var reader io.Reader = bytes.NewReader(body)
	switch format := string(match[2]); format {
	case "gz":
		reader, err = gzip.NewReader(reader)
	case "xz":
		reader, err = xz.NewReader(reader)
	case "bz2":
		reader = bzip2.NewReader(reader)
	case "zst":
		var decoder *zstd.Decoder
		if decoder, err = zstd.NewReader(reader); err == nil {
			defer decoder.Close()
			reader = decoder
		}
	default:
		err = fmt.Errorf("compressione non riconosciuta: %s", format)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return parseRPMIndex(io.LimitReader(reader, maxRPMIndexBytes), url)
}

func parseRPMIndex(reader io.Reader, url string) ([]rpmPackage, error) {
	type entries struct {
		List []struct {
			Name string `xml:"name,attr"`
		} `xml:"entry"`
	}
	names := func(from entries) (out []string) {
		for _, entry := range from.List {
			out = append(out, entry.Name)
		}
		return out
	}
	out, decoder := []rpmPackage{}, xml.NewDecoder(reader)
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", url, err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "package" {
			continue
		}
		var item struct {
			Name    string `xml:"name"`
			Arch    string `xml:"arch"`
			Version struct {
				Version string `xml:"ver,attr"`
				Release string `xml:"rel,attr"`
			} `xml:"version"`
			Time struct {
				Build int64 `xml:"build,attr"`
			} `xml:"time"`
			Location struct {
				Href string `xml:"href,attr"`
			} `xml:"location"`
			Provides entries `xml:"format>provides"`
			Requires entries `xml:"format>requires"`
		}
		if err := decoder.DecodeElement(&item, &start); err != nil {
			return nil, fmt.Errorf("%s: %w", url, err)
		}
		if item.Arch != rpmArch() && item.Arch != "noarch" {
			continue
		}
		out = append(out, rpmPackage{item.Name, item.Arch, item.Version.Version, item.Version.Release,
			url + "/" + item.Location.Href, item.Time.Build, names(item.Provides), names(item.Requires)})
	}
}

var rpmSegment = regexp.MustCompile(`~|\^|\d+|[a-zA-Z]+`)

// compareRPM ordina due versioni come fa rpm: "~" viene prima di tutto, anche
// della fine, e i numeri dopo le lettere.
func compareRPM(a, b string) int {
	x, y := rpmSegment.FindAllString(a, -1), rpmSegment.FindAllString(b, -1)
	rank := func(list []string, i int) (int, string) {
		switch {
		case i >= len(list):
			return 1, ""
		case list[i] == "~":
			return 0, ""
		case list[i] == "^":
			return 2, ""
		case list[i][0] > '9':
			return 3, list[i]
		}
		return 4, strings.TrimLeft(list[i], "0")
	}
	for i := 0; i < max(len(x), len(y)); i++ {
		kindA, textA := rank(x, i)
		kindB, textB := rank(y, i)
		order := cmp.Compare(kindA, kindB)
		if order == 0 && kindA == 4 {
			order = cmp.Compare(len(textA), len(textB))
		}
		if order == 0 {
			order = strings.Compare(textA, textB)
		}
		if order != 0 {
			return order
		}
	}
	return 0
}

func (p rpmPackage) newer(than rpmPackage) bool {
	order := compareRPM(p.version, than.version)
	return order > 0 || order == 0 && compareRPM(p.release, than.release) > 0
}

func (p rpmPackage) better(than rpmPackage) bool {
	if trial := strings.Contains(p.version, "~"); trial != strings.Contains(than.version, "~") {
		return !trial
	}
	return p.newer(than)
}

// rpmSet sono i pacchetti tra cui scegliere, uno per nome.
type rpmSet map[string]rpmPackage

// newRPMSet tiene di ogni pacchetto la versione pin, se la pubblica, o l'ultima: una
// di prova, "~", solo se non ce ne sono altre.
func newRPMSet(list []rpmPackage, pin string) rpmSet {
	out := rpmSet{}
	for _, item := range list {
		if known, ok := out[item.name]; !ok || known.full() != pin && (item.full() == pin || item.better(known)) {
			out[item.name] = item
		}
	}
	return out
}

// provider è il pacchetto che offre una funzione; tra più d'uno il primo per nome.
func (s rpmSet) provider(capability string, wanted func(name string) bool) *rpmPackage {
	var found *rpmPackage
	for name, item := range s {
		if (found == nil || name < found.name) && wanted(name) && (name == capability || slices.Contains(item.provides, capability)) {
			found = &item
		}
	}
	return found
}

// library: Remi chiede una delle sue con il nome del pacchetto, "remi-libzip(x86-64)".
func library(capability string) bool {
	return strings.Contains(capability, ".so") || strings.HasPrefix(capability, "remi-lib")
}

// complete aggiunge a chosen i pacchetti di s richiesti dagli altri, tra quelli
// wanted, e restituisce le librerie che nessuno di loro contiene.
func (s rpmSet) complete(chosen []rpmPackage, wanted func(name string) bool) (all []rpmPackage, missing []string) {
	seen := map[string]bool{}
	offers := func(capability string) bool {
		return slices.ContainsFunc(chosen, func(p rpmPackage) bool {
			return p.name == capability || slices.Contains(p.provides, capability)
		})
	}
	for i := 0; i < len(chosen); i++ { // cresce mentre si legge
		for _, capability := range chosen[i].requires {
			if seen[capability] || offers(capability) {
				continue
			}
			seen[capability] = true
			if item := s.provider(capability, wanted); item != nil {
				chosen = append(chosen, *item)
			} else if library(capability) {
				missing = append(missing, capability)
			}
		}
	}
	return chosen, missing
}

// rpmNeeds è ciò che i pacchetti scelti chiedono al sistema.
type rpmNeeds struct{ libraries []string }

// rpmPackages scarica e verifica in target i pacchetti di una versione.
func rpmPackages(app *recipe, wanted Version, extensions []string, dir, target string, needs *rpmNeeds) []jobs.Step {
	from, chosen := wanted.source, []rpmPackage(nil)
	return []jobs.Step{
		step("leggo il repository ufficiale di "+app.Name+" "+wanted.Version, func(logLine func(string)) error {
			if from.system {
				return nil
			}
			logLine(from.url)
			list, err := rpmIndex(from)
			if err != nil {
				return err
			}
			chosen, needs.libraries, err = chooseRPM(app, wanted, extensions, list)
			return err
		}),
		step("scarico e verifico i pacchetti", func(logLine func(string)) error {
			if from.system {
				// verificati da dnf con le chiavi del sistema; l'aggiornamento serve
				// a chi ha già una versione precedente
				if err := installSystem(logLine, app.system...); err != nil {
					return err
				}
				return execute(logLine, "", append([]string{"dnf", "-y", "upgrade"}, app.system...)...)
			}
			return downloadRPM(chosen, from.key, dir, target, logLine)
		}),
	}
}

func chooseRPM(app *recipe, wanted Version, extensions []string, list []rpmPackage) (chosen []rpmPackage, missing []string, err error) {
	from := wanted.source
	if from.pin != "" && !slices.ContainsFunc(list, func(p rpmPackage) bool { return p.full() == from.pin }) {
		return nil, nil, fmt.Errorf("la versione %s non è più pubblicata: aggiorna l'elenco e riprova", from.pin)
	}
	set, names, prefix := newRPMSet(list, from.pin), app.packages(wanted.Series), ""
	if app.extensions != nil {
		prefix = app.extensions(wanted.Series)
	}
	for _, name := range slices.Sorted(mapKeys(set)) {
		if names.MatchString(name) {
			chosen = append(chosen, set[name])
		}
	}
	if len(chosen) == 0 {
		return nil, nil, errors.New("il repository non contiene i pacchetti attesi")
	}
	for _, extension := range extensions {
		item, ok := set[prefix+extension]
		if !ok {
			return nil, nil, fmt.Errorf("il repository non pubblica più l'estensione %s: toglila da quelle di %s e riprova", extension, app.Name)
		}
		chosen = append(chosen, item)
	}
	chosen, missing = set.complete(chosen, func(name string) bool {
		if app.follow != nil && app.follow.MatchString(name) {
			return true
		}
		extension, ok := strings.CutPrefix(name, prefix)
		return prefix != "" && ok && !notExtensions.MatchString(extension)
	})
	missing = slices.DeleteFunc(missing, func(capability string) bool { return app.skip != nil && app.skip.MatchString(capability) })
	return chosen, missing, nil
}

func mapKeys(s rpmSet) func(func(string) bool) {
	return func(yield func(string) bool) {
		for name := range s {
			if !yield(name) {
				return
			}
		}
	}
}

// downloadRPM mette in target solo file verificati.
func downloadRPM(list []rpmPackage, key []byte, dir, target string, logLine func(string)) error {
	keyring, err := rpmKeyring(dir, key)
	if err != nil {
		return err
	}
	for _, item := range list {
		logLine(item.url)
		name := item.url[strings.LastIndex(item.url, "/")+1:]
		file := filepath.Join(dir, name)
		if err := download(item.url, file, maxPackageBytes); err != nil {
			return err
		}
		if err := verifyRPM(keyring, file, item.id()); err != nil {
			return err
		}
		if err := os.Rename(file, filepath.Join(target, name)); err != nil {
			return err
		}
	}
	return nil
}

// rpmKeyring crea in dir un archivio di rpm con le sole chiavi indicate.
func rpmKeyring(dir string, keys ...[]byte) (string, error) {
	keyring, err := os.MkdirTemp(dir, "rpm-")
	if err != nil {
		return "", err
	}
	for _, key := range keys {
		file := filepath.Join(keyring, "key.asc")
		if err := os.WriteFile(file, key, 0o600); err != nil {
			return "", err
		}
		if _, stderr, err := system.Exec(nil, "rpmkeys", "--dbpath", keyring, "--import", file); err != nil {
			return "", fmt.Errorf("chiave non accettata da rpm: %s", strings.TrimSpace(stderr))
		}
	}
	return keyring, nil
}

// verifyRPM: rpm accetterebbe anche un pacchetto senza firma, se non gli si
// chiede il contrario. La firma non dice quale pacchetto è: id sì, altrimenti un
// server compromesso potrebbe darne uno autentico ma vecchio.
func verifyRPM(keyring, file, id string) error {
	name := filepath.Base(file)
	stdout, stderr, err := system.Exec(nil, "rpmkeys", "--dbpath", keyring, "--define", "_pkgverify_level all", "--checksig", file)
	if err == nil && !strings.HasSuffix(strings.TrimSpace(stdout), "signatures OK") {
		err = errors.New(strings.TrimSpace(stdout))
	}
	if err != nil {
		return badSignature(name, errors.Join(err, errors.New(strings.TrimSpace(stdout+stderr))))
	}
	found, stderr, err := system.Exec(nil, "rpm", "--query", "--package", "--nosignature", "--queryformat", "%{NAME}-%{VERSION}-%{RELEASE}.%{ARCH}", file)
	if err != nil {
		return errors.New(strings.TrimSpace(stderr))
	}
	if found != id {
		return fmt.Errorf("il server ha dato un pacchetto diverso da quello richiesto: %s invece di %s", found, id)
	}
	return nil
}

// extractRPM: gli script del pacchetto non girano, come per i .deb.
func extractRPM(file, root string, logLine func(string)) error {
	if !packages.Has("cpio") {
		if err := installSystem(logLine, "cpio"); err != nil {
			return err
		}
	}
	return execute(logLine, root, "bash", "-o", "pipefail", "-c",
		`rpm2cpio "$0" | cpio --extract --make-directories --preserve-modification-time --quiet --no-absolute-filenames --no-preserve-owner`, file)
}

// installSystem installa dei pacchetti di sistema che mancano.
func installSystem(logLine func(string), names ...string) error {
	if !packages.RHEL() {
		return aptInstall(logLine, "--no-upgrade", names...)
	}
	missing := []string{}
	for _, name := range names {
		if _, _, err := system.Exec(nil, "rpm", "--query", "--whatprovides", name); err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return dnfInstall(logLine, missing...)
}

var noMatch = regexp.MustCompile(`(?:No match for argument|Unable to find a match): (\S+)`)

func dnfInstall(logLine func(string), names ...string) error {
	unknown := ""
	err := execute(func(text string) {
		if match := noMatch.FindStringSubmatch(text); match != nil {
			unknown = match[1]
		}
		logLine(text)
	}, "", append([]string{"dnf"}, packages.DNFInstall(names...)...)...)
	if err != nil && unknown != "" {
		return fmt.Errorf("i repository di questo sistema non hanno %s, quindi il programma non può funzionare", unknown)
	}
	return err
}

// rpmLibraries installa le librerie che i pacchetti estratti chiedono: dai
// repository del sistema, da EPEL o, se è lì che stanno, da app.support.
func rpmLibraries(app *recipe, needs rpmNeeds, dir, root string, logLine func(string)) error {
	names := append([]string{}, app.system...)
	if !app.rotatesLogs {
		names = append(names, "logrotate")
	}
	files, missing := []string{}, needs.libraries
	if app.support != nil {
		var err error
		if files, missing, err = supportLibraries(app.support(), missing, dir, logLine); err != nil {
			return err
		}
	}
	missing = slices.DeleteFunc(slices.Clone(missing), provided)
	for _, name := range names {
		if !provided(name) {
			missing = append(missing, name)
		}
	}
	if app.epel && (len(missing) > 0 || len(files) > 0) {
		if err := enableEPEL(dir, logLine); err != nil {
			return err
		}
		enableCRB(logLine)
	}
	if wanted := append(files, missing...); len(wanted) > 0 {
		if err := dnfInstall(logLine, wanted...); err != nil {
			return err
		}
	}
	err := linked(app, root)
	if err == nil {
		return nil
	}
	// una libreria c'è ma è troppo vecchia per il programma
	logLine(err.Error() + "\naggiorno le librerie già presenti")
	owners := []string{}
	for _, capability := range needs.libraries {
		stdout, _, err := system.Exec(nil, "rpm", "--query", "--whatprovides", "--queryformat", "%{NAME}\n", capability)
		if name, _, _ := strings.Cut(stdout, "\n"); err == nil && !slices.Contains(owners, name) {
			owners = append(owners, name)
		}
	}
	if len(owners) == 0 {
		return err
	}
	if err := execute(logLine, "", append([]string{"dnf", "-y", "upgrade"}, owners...)...); err != nil {
		return err
	}
	return linked(app, root)
}

// provided: il sistema ha già un pacchetto o una libreria.
func provided(capability string) bool {
	_, _, err := system.Exec(nil, "rpm", "--query", "--whatprovides", capability)
	return err == nil
}

// supportLibraries scarica le librerie che chi pubblica il programma tiene
// accanto, con nomi diversi da quelle del sistema. Si installano nel sistema, che
// però non conosce quel repository: a rinnovarle è ogni aggiornamento del programma.
func supportLibraries(from source, wanted []string, dir string, logLine func(string)) (files, missing []string, err error) {
	list, err := rpmIndex(from)
	if err != nil {
		return nil, nil, err
	}
	// solo librerie, non i programmi che ne contengono una copia
	set := newRPMSet(slices.DeleteFunc(list, func(p rpmPackage) bool { return !supportName.MatchString(p.name) }), "")
	all := func(string) bool { return true }
	chosen := []rpmPackage{}
	for _, capability := range wanted {
		item := set.provider(capability, all)
		if item == nil || provided(capability) && !provided(item.name) {
			missing = append(missing, capability)
		} else if !slices.ContainsFunc(chosen, func(p rpmPackage) bool { return p.name == item.name }) {
			chosen = append(chosen, *item)
		}
	}
	chosen, _ = set.complete(chosen, all) // il resto lo trova dnf
	chosen = slices.DeleteFunc(chosen, func(p rpmPackage) bool {
		_, _, err := system.Exec(nil, "rpm", "--query", p.id())
		return err == nil
	})
	target := filepath.Join(dir, "support")
	if err := os.MkdirAll(target, 0o700); err != nil {
		return nil, nil, err
	}
	if err := downloadRPM(chosen, from.key, dir, target, logLine); err != nil {
		return nil, nil, err
	}
	files, err = filepath.Glob(filepath.Join(target, "*.rpm"))
	return files, missing, err
}

var supportName = regexp.MustCompile(`^(gd3php|ImageMagick7-libs|libicu\d+|oniguruma5php|remi-lib[a-z0-9]+(-awesome)?)$`)

// enableCRB attiva il repository delle librerie per chi sviluppa, che fa parte
// del sistema ma è spento: i pacchetti di EPEL lo danno per attivo e su RHEL 9 è
// lì che sta libmemcached. Se non ci riesce, per esempio su un RHEL senza
// abbonamento, a dire che cosa manca sarà l'installazione.
func enableCRB(logLine func(string)) {
	if stdout, _, err := system.Exec(nil, "crb", "status"); err != nil || !strings.Contains(stdout, "disabled") {
		return
	}
	logLine("attivo CRB, il repository del sistema di cui EPEL ha bisogno")
	if !provided("dnf-command(config-manager)") {
		if err := dnfInstall(logLine, "dnf-command(config-manager)"); err != nil {
			logLine(err.Error())
			return
		}
	}
	if err := execute(logLine, "", "crb", "enable"); err != nil {
		logLine(err.Error())
	}
}

const epelRelease = "https://dl.fedoraproject.org/pub/epel/epel-release-latest-%s.noarch.rpm"

// enableEPEL aggiunge al sistema il repository del progetto Fedora per RHEL, da
// cui PHP prende alcune librerie. Resta: così si aggiornano con il sistema.
func enableEPEL(dir string, logLine func(string)) error {
	if provided("epel-release") {
		return nil
	}
	_, release := packages.Distro()
	logLine("aggiungo EPEL, il repository di Fedora per RHEL, che contiene alcune librerie di PHP")
	key, err := epelKeys.ReadFile("keys/epel-" + release + ".asc")
	if err != nil {
		return err
	}
	keyring, err := rpmKeyring(dir, key)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "epel-release.rpm")
	if err := download(fmt.Sprintf(epelRelease, release), file, 1<<20); err != nil {
		return err
	}
	stdout, stderr, err := system.Exec(nil, "rpm", "--query", "--package", "--nosignature", "--queryformat", "%{NAME}\n%{NAME}-%{VERSION}-%{RELEASE}.%{ARCH}", file)
	name, id, _ := strings.Cut(stdout, "\n")
	if err != nil || name != "epel-release" {
		return fmt.Errorf("pacchetto di EPEL non riconosciuto: %s", strings.TrimSpace(stdout+stderr))
	}
	if err := verifyRPM(keyring, file, id); err != nil {
		return err
	}
	return dnfInstall(logLine, file)
}
