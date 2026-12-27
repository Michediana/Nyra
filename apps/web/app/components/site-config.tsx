import { useCallback, useEffect, useState } from "react";
import { CodeEditor } from "~/components/code-editor";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { apiFetch } from "~/lib/api";
import { post, type PostResult, type Site } from "~/lib/sites";

/** SiteConfigResult in @nyra/protocol. */
type SiteConfigData = { nginx: string; php: string | null; generated: string };

const SECTIONS = {
  nginx: {
    title: "Direttive di nginx",
    description:
      "Vengono aggiunte alla configurazione del sito, prima delle regole generate da Nyra. Restano anche quando cambi le altre impostazioni.",
    example: "client_max_body_size 256m;",
  },
  php: {
    title: "Impostazioni di PHP",
    description:
      "Valgono solo per questo sito e vincono su quelle del php.ini, che si modifica dall'App Store.",
    example: "php_value[memory_limit] = 512M",
  },
};

function Section({
  site,
  name,
  saved,
  onSaved,
}: {
  site: Site;
  name: keyof typeof SECTIONS;
  saved: string;
  onSaved: () => Promise<void>;
}) {
  const [text, setText] = useState(saved);
  // l'agent sistema gli a capo
  useEffect(() => setText(saved), [saved]);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);
  const { title, description, example } = SECTIONS[name];

  const save = async () => {
    setBusy(true);
    const next = await post("/api/sites/config", { domain: site.domain, name, content: text });
    setResult(next);
    if (!next.error) await onSaved();
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>
          {description} Ad esempio: <code className="font-mono">{example}</code>
        </CardDescription>
      </CardHeader>
      <CardContent>
        <div className="h-56 overflow-hidden rounded-lg border">
          <CodeEditor
            path={`site/${site.domain}/${name}.ini`}
            label={title}
            value={text}
            readOnly={busy}
            onChange={setText}
          />
        </div>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-3">
        <Button disabled={busy || text === saved} onClick={() => void save()}>
          {busy ? "Verifico…" : "Salva e applica"}
        </Button>
        {result?.error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {`Non applicate, il sito resta com'era.\n${result.error}`}
          </p>
        ) : result && !busy ? (
          <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
            Salvato.{result.warning ? ` ${result.warning}` : ""}
          </p>
        ) : null}
      </CardFooter>
    </Card>
  );
}

export function SiteConfig({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const [data, setData] = useState<SiteConfigData | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/config?domain=${encodeURIComponent(site.domain)}`);
      const body = (await response.json().catch(() => null)) as
        | (SiteConfigData & { error?: string })
        | null;
      if (response.ok && body) {
        setData(body);
        setError(null);
      } else {
        setError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, [site.domain]);
  // site cambia dopo ogni salvataggio delle altre schede: la configurazione anche
  useEffect(() => {
    if (isAdmin) void load();
  }, [isAdmin, load, site]);

  if (!isAdmin) {
    return (
      <p className="text-sm text-muted-foreground">
        Solo un amministratore può vedere e modificare la configurazione.
      </p>
    );
  }
  if (error) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {error}
      </p>
    );
  }
  if (!data) return <p className="text-sm text-muted-foreground">Leggo la configurazione…</p>;

  return (
    <div className="flex flex-col gap-4">
      <Section site={site} name="nginx" saved={data.nginx} onSaved={load} />
      {data.php !== null ? (
        <Section site={site} name="php" saved={data.php} onSaved={load} />
      ) : null}
      <Card>
        <CardHeader>
          <CardTitle>Configurazione generata</CardTitle>
          <CardDescription>
            È quella che nginx usa per il sito, in sola lettura: Nyra la riscrive a ogni modifica.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <pre className="max-h-96 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs">
            {data.generated}
          </pre>
        </CardContent>
      </Card>
    </div>
  );
}
