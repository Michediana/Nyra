import { useState, type ReactNode } from "react";
import { ChevronRightIcon, DownloadIcon } from "lucide-react";
import { CopyButton } from "~/components/db-dialogs";
import { ScrollTabsList } from "~/components/scroll-tabs-list";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "~/components/ui/collapsible";
import { Tabs, TabsContent, TabsTrigger } from "~/components/ui/tabs";

const FILE = "nyra-ca.crt";

function Command({ children }: { children: string }) {
  return (
    <span className="mt-1 flex items-center gap-2 rounded-md bg-muted px-3 py-1 font-mono text-xs">
      <span className="min-w-0 flex-1 break-all">{children}</span>
      <CopyButton label="comando" value={children} />
    </span>
  );
}

const guides: { id: string; name: string; steps: ReactNode[]; note?: ReactNode }[] = [
  {
    id: "windows",
    name: "Windows",
    steps: [
      <>Apri il file {FILE} con un doppio clic e premi «Installa certificato…».</>,
      <>Scegli «Utente corrente», poi «Colloca tutti i certificati nel seguente archivio».</>,
      <>
        Premi «Sfoglia…», scegli «Autorità di certificazione radice attendibili» e completa la
        procedura, confermando l&apos;avviso di Windows.
      </>,
      <>Chiudi del tutto il browser e riaprilo.</>,
    ],
    note: (
      <>
        In alternativa, dal Prompt dei comandi, nella cartella del file:
        <Command>{`certutil -user -addstore Root ${FILE}`}</Command>
      </>
    ),
  },
  {
    id: "macos",
    name: "macOS",
    steps: [
      <>Apri il file {FILE} con un doppio clic: si aggiunge in Accesso Portachiavi.</>,
      <>Cerca «Nyra CA» in Accesso Portachiavi e apri il certificato con un doppio clic.</>,
      <>
        Apri la sezione «Attendibilità» e, in «Quando si utilizza questo certificato», scegli «Fidati
        sempre».
      </>,
      <>Chiudi la finestra, conferma con la password del Mac e riapri il browser.</>,
    ],
    note: (
      <>
        In alternativa, dal Terminale, nella cartella del file:
        <Command>{`sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain ${FILE}`}</Command>
      </>
    ),
  },
  {
    id: "linux",
    name: "Linux",
    steps: [
      <>
        Per il sistema (curl, git e simili), su Debian e Ubuntu:
        <Command>{`sudo cp ${FILE} /usr/local/share/ca-certificates/ && sudo update-ca-certificates`}</Command>
      </>,
      <>
        Su RHEL, AlmaLinux, Rocky Linux e Fedora:
        <Command>{`sudo cp ${FILE} /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust`}</Command>
      </>,
      <>
        Chrome ha un elenco suo: in Impostazioni → Privacy e sicurezza → Sicurezza → Gestisci
        certificati importa il file tra i certificati attendibili. Per Firefox vedi la sua scheda.
      </>,
    ],
  },
  {
    id: "firefox",
    name: "Firefox",
    steps: [
      <>
        Su Windows e macOS le versioni recenti usano le autorità aggiunte al sistema: segui prima la
        guida del tuo sistema e riavvia Firefox.
      </>,
      <>
        Se l&apos;avviso resta, o su Linux: Impostazioni → Privacy e sicurezza → Certificati → Mostra
        certificati → Autorità → Importa.
      </>,
      <>
        Scegli {FILE} e spunta «Dai fiducia a questa CA per l&apos;identificazione di siti web».
      </>,
    ],
  },
  {
    id: "android",
    name: "Android",
    steps: [
      <>Copia il file {FILE} sul telefono.</>,
      <>
        Nelle Impostazioni cerca «Certificato CA»: di solito è in Sicurezza → Crittografia e
        credenziali → Installa un certificato.
      </>,
      <>Premi «Installa comunque» e scegli il file.</>,
    ],
    note: "Vale per Chrome. Molte app ignorano le autorità aggiunte a mano.",
  },
  {
    id: "ios",
    name: "iPhone e iPad",
    steps: [
      <>Invia il file {FILE} al dispositivo, ad esempio con AirDrop o per email, e aprilo.</>,
      <>In Impostazioni apri «Profilo scaricato» e premi «Installa».</>,
      <>
        Vai in Impostazioni → Generali → Info → Impostazioni attendibilità certificati e attiva «Nyra
        CA». Senza questo passaggio l&apos;avviso resta.
      </>,
    ],
  },
];

/** Come rendere attendibile su un dispositivo la CA che firma i certificati di questo server. */
export function SiteCaGuide({ domain }: { domain: string }) {
  const [system, setSystem] = useState("windows");
  return (
    <Collapsible className="group/guide flex min-w-0 flex-col gap-3 text-sm">
      <CollapsibleTrigger type="button" className="flex items-center gap-1 self-start text-left font-medium">
        <ChevronRightIcon className="size-4 shrink-0 transition-transform group-data-[state=open]/guide:rotate-90" />
        Come togliere l&apos;avviso dai propri dispositivi
      </CollapsibleTrigger>
      <CollapsibleContent className="flex min-w-0 flex-col gap-4">
        <p className="text-muted-foreground">
          Scarica il certificato della CA di questo server e installalo su ogni dispositivo da cui
          apri il sito. Basta una volta: vale per tutti i siti con un certificato autofirmato di
          questo server, anche dopo i rinnovi.
        </p>
        <Button variant="outline" size="sm" className="self-start" asChild>
          <a href="/api/sites/ca" download={FILE}>
            <DownloadIcon data-icon="inline-start" />
            Scarica {FILE}
          </a>
        </Button>
        <Tabs value={system} onValueChange={setSystem} className="flex min-w-0 flex-col gap-3">
          <ScrollTabsList active={system}>
            {guides.map((guide) => (
              <TabsTrigger key={guide.id} value={guide.id}>
                {guide.name}
              </TabsTrigger>
            ))}
          </ScrollTabsList>
          {guides.map((guide) => (
            <TabsContent key={guide.id} value={guide.id} className="flex flex-col gap-3">
              <ol className="flex list-decimal flex-col gap-2 pl-5">
                {guide.steps.map((step, index) => (
                  <li key={index}>{step}</li>
                ))}
              </ol>
              {guide.note ? <div className="text-muted-foreground">{guide.note}</div> : null}
            </TabsContent>
          ))}
        </Tabs>
        <ul className="flex list-disc flex-col gap-1 pl-5 text-xs text-muted-foreground">
          <li>
            Apri il sito con il suo nome (https://{domain}) e non con l&apos;indirizzo IP, che il
            certificato non copre. Il nome deve portare a questo server, tramite il DNS della rete o
            il file hosts del dispositivo.
          </li>
          <li>
            Installala solo su dispositivi tuoi o che gestisci: chi ottenesse il controllo di questo
            server potrebbe farsi passare per qualsiasi sito su quei dispositivi. Se dismetti il
            server, rimuovila.
          </li>
        </ul>
      </CollapsibleContent>
    </Collapsible>
  );
}
