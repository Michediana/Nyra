package stack

import (
	_ "embed"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

// Le chiavi di chi pubblica Node.js, da https://github.com/nodejs/release-keys:
// quelle attive a dicembre 2026 e quelle che hanno firmato versioni dalla 16 in
// poi. Le impronte sono elencate nel README di Node.js. Una versione firmata da
// una persona nuova non si installa finché la sua chiave non viene aggiunta.
//
//	108F52B48DB57BB0CC439B2997B01419BD92F80A  Ruy Adorno
//	5BE8A3F6C8A5C01D106C0AD820B1A390B168D356  Antoine du Hamel
//	655F3B5C1FB3FA8D1A0CA6BDE4A7D232B936D2FD  Stewart X Addison
//	890C08DB8579162FEE0DF9DB8BEAB4DFCF555EF4  Rafael Gonzaga
//	A363A499291CBBC940DD62E41F10027AF002F8B0  Ulises Gascón
//	C82FA3AE1CBEDC6BE46B9360C43CEC45C17AB93C  Richard Lau
//	DD792F5973C6DE52C432CBDAC77ABFA00DDBF2B7  Juan José Arboleda
//	F97B429D4DB00B9643F6A4C645D265CD0412B8B5  Marco Ippolito
//
// Non più usate:
//
//	141F07595B7B3FFE74309A937405533BE57C7D57  Bryan English
//	4ED778F539E3634C779C87C6D7062848A1AB005C  Beth Griggs
//	61FC681DFB92A079F1685E77973F295594EC4689  Juan José Arboleda
//	74F12602B6F1C4E913FAA37AD3A89613643B6201  Danielle Adams
//	8FCCA13FEF1D0C2E91008E09770F7A9A5AE15600  Michaël Zasso
//	C0D6248439F1D5604AAFFB4021D900FFDB233756  Antoine du Hamel
//	C4F0DFFF4E8C1A8236409D08E73BC641CC11F4C8  Myles Borins
//	CC68F5A3106FF448322E48ED27F5E38D5B0A215F  Marco Ippolito
//
//go:embed keys/node.asc
var nodeKeys []byte

const (
	nodeFiles    = "https://nodejs.org/dist/"
	nodeSchedule = "https://raw.githubusercontent.com/nodejs/Release/main/schedule.json"
	nodeOldest   = "16"
)

var node = &recipe{
	ID: "node", Name: "Node.js", Category: "runtime",
	Description: "Runtime JavaScript con npm, dagli archivi ufficiali di nodejs.org. " +
		"Non è un servizio: lo usano le app, ognuna con la versione che le serve.",
	major:       true,
	system:      []string{"libatomic1"}, // dalla 26
	rotatesLogs: true,                   // non ne ha
	binaries:    []string{"bin/node"},
	versions:    nodeVersions,
	// i pacchetti globali di npm andrebbero nella cartella della versione, che un
	// aggiornamento elimina
	arrange: func(root string, p paths) error {
		return system.WriteAtomic(root+"/lib/node_modules/npm/npmrc", []byte("prefix="+p.data()+"\n"), 0o644)
	},
	prepare: func(p paths) error { return os.Chmod(p.data(), 0o755) },
}

var (
	nodeVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`) // le versioni di prova hanno un suffisso
	nodeArch    = map[string]string{"amd64": "x64", "arm64": "arm64"}
)

func nodeVersions(_, _ string) ([]Version, error) {
	var list []struct {
		Version string   `json:"version"`
		Date    string   `json:"date"`
		Files   []string `json:"files"`
	}
	if err := fetchJSON(nodeFiles+"index.json", &list); err != nil {
		return nil, err
	}
	var schedule map[string]struct {
		LTS string `json:"lts"`
		End string `json:"end"`
	}
	if err := fetchJSON(nodeSchedule, &schedule); err != nil {
		return nil, err
	}
	today, target := time.Now().Format(time.DateOnly), "linux-"+nodeArch[runtime.GOARCH]
	out := []Version{}
	for _, item := range list {
		version := strings.TrimPrefix(item.Version, "v")
		series, _, _ := strings.Cut(version, ".")
		if !nodeVersion.MatchString(item.Version) || !slices.Contains(item.Files, target) || compare(series, nodeOldest) < 0 {
			continue
		}
		folder := nodeFiles + item.Version + "/"
		next := Version{
			Version: version, Series: series, Support: "stable", ReleasedAt: &item.Date,
			source: source{
				key:   nodeKeys,
				files: []string{folder + "node-" + item.Version + "-" + target + ".tar.gz"},
				sums:  folder + "SHASUMS256.txt",
			},
		}
		if plan, ok := schedule["v"+series]; ok && plan.End != "" {
			next.SupportEndsAt = &plan.End
			if plan.End < today {
				next.Support = "eol"
			} else if plan.LTS != "" && plan.LTS <= today {
				next.Support = "lts"
			}
		}
		out = append(out, next)
	}
	return out, nil
}
