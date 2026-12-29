package sites

import (
	"fmt"
	"strings"
)

// rewrites sono le regole di ogni tipo di sito, oltre a "default". Valgono
// quando i file li serve nginx: Apache e OpenLiteSpeed leggono i .htaccess del sito.
var rewrites = map[string][]string{
	"php":    {"none", "wordpress", "prestashop"},
	"static": {"spa", "html"},
}

// staticFiles sono gli argomenti di try_files per un sito statico.
func (r *record) staticFiles() string {
	switch r.Rewrite {
	case "spa":
		return "$uri $uri/ /index.html"
	case "html":
		return "$uri $uri.html $uri/ =404"
	}
	return "$uri $uri/ =404"
}

// phpRewrite: cosa succede se un file non c'è, e le regole da mettere prima e
// dopo quella che esegue PHP. Tra le location con un'espressione regolare vince
// la prima scritta, quindi i divieti vanno in before.
func (r *record) phpRewrite() (before, fallback, after string) {
	const front = "/index.php?$query_string"
	switch r.Rewrite {
	case "none":
		return "", "=404", ""
	case "wordpress":
		// un file PHP tra quelli caricati è quasi sempre un attacco
		return `    location ~* ^/wp-content/uploads/.*\.php$ {
        deny all;
    }
`, front, ""
	case "prestashop":
		return prestashopBefore(), front, prestashopAdmin
	}
	return "", front, ""
}

// prestashopBefore segue la configurazione indicata da PrestaShop 9, valida
// anche per le versioni precedenti:
// https://devdocs.prestashop-project.org/9/basics/installation/advanced/nginx/
func prestashopBefore() string {
	var conf strings.Builder
	// l'immagine 123 sta in /img/p/1/2/3/123.jpg
	const image = `(jpe?g|png|webp|avif)`
	for digits := 1; digits <= 8; digits++ {
		path, name := "", ""
		for digit := 1; digit <= digits; digit++ {
			path += fmt.Sprintf("$%d/", digit)
			name += fmt.Sprintf("$%d", digit)
		}
		fmt.Fprintf(&conf, "    rewrite ^/%s(?<size>-[\\w-]+)?/.+\\.(?<ext>%s)$ /img/p/%s%s$size.$ext last;\n",
			strings.Repeat(`(\d)`, digits), strings.Trim(image, "()"), path, name)
	}
	conf.WriteString(`    rewrite ^/c/([\w.-]+)/.+\.` + image + `$ /img/c/$1.$2 last;
    rewrite ^/api/?(.*)$ /webservice/dispatcher.php?url=$1 last;
    rewrite ^(/install(?:-dev)?/sandbox)/.* $1/test.php last;
    location ~ ^/(app|bin|cache|classes|config|controllers|docs|localization|override|src|tests|tools|translations|var|vendor)/ {
        deny all;
    }
    location ~ ^/modules/.*/vendor/ {
        deny all;
    }
    location ~ \.(log|tpl|twig|sass|yml)$ {
        deny all;
    }
    location ~ ^/(img|upload)/.*\.php$ {
        deny all;
    }
`)
	return conf.String()
}

// prestashopAdmin: l'amministrazione ha un index.php suo, in una cartella che
// all'installazione prende un nome casuale ma inizia sempre con "admin".
const prestashopAdmin = `    location ~ ^/(?<admin>admin[^/]*)/ {
        try_files $uri $uri/ /$admin/index.php?$query_string;
    }
`
