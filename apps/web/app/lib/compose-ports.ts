/** Le porte che un file compose pubblica su tutti gli indirizzi del server.
 * Legge solo le sezioni ports, riga per riga: serve per un avviso, e un caso
 * insolito che sfugge non fa danni. */
export function exposedPorts(compose: string): string[] {
  const out = new Set<string>();
  let section = -1; // rientro della riga "ports:", -1 fuori
  let long: { published?: string; hostIp?: string } | null = null;

  const add = (published: string | undefined, hostIp: string | undefined) => {
    if (published && !isPrivate(hostIp)) out.add(published);
  };
  const flush = () => {
    if (long) add(long.published, long.hostIp);
    long = null;
  };

  for (const raw of compose.split(/\r?\n/)) {
    const line = raw.replace(/(^|\s)#.*$/, "");
    if (!line.trim()) continue;
    const indent = line.search(/\S/);
    const text = line.trim();

    if (section >= 0 && (indent < section || (indent === section && !text.startsWith("-")))) {
      flush();
      section = -1;
    }
    if (section < 0) {
      const start = /^ports:\s*(.*)$/.exec(text);
      if (!start) continue;
      const inline = /^\[(.*)\]$/.exec(start[1] ?? "");
      if (inline) for (const item of (inline[1] ?? "").split(",")) short(item, add);
      else section = indent;
      continue;
    }

    const item = /^-\s*(.*)$/.exec(text);
    if (item) flush();
    const body = item ? (item[1] ?? "") : text;
    const field = /^(\w+):\s+(.*)$/.exec(body);
    if (field) {
      long ??= {};
      if (field[1] === "published") long.published = unquote(field[2] ?? "");
      if (field[1] === "host_ip") long.hostIp = unquote(field[2] ?? "");
    } else if (item) {
      short(body, add);
    }
  }
  flush();
  return [...out];
}

const unquote = (value: string) => value.trim().replace(/^["']|["']$/g, "");

/** Senza indirizzo la porta è di tutti; da una variabile non si può sapere. */
const isPrivate = (hostIp: string | undefined) =>
  hostIp !== undefined && /^(127\.|\[?::1\]?$|localhost$|\$)/.test(hostIp);

/** "8080:80", "127.0.0.1:8080:80/tcp", "[::1]:8080:80", "${PORT:-8080}:80" */
function short(value: string, add: (published?: string, hostIp?: string) => void) {
  const parts = unquote(value)
    .replace(/\/\w+$/, "")
    .match(/(\[[^\]]*\]|\$\{[^}]*\}|[^:[\]])+/g);
  if (!parts || parts.length < 2) return; // porta scelta da Docker, cambia ogni volta
  add(parts.at(-2), parts.length > 2 ? parts[0] : undefined);
}
