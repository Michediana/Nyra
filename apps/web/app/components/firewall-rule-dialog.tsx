import { useState } from "react";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";

export type RuleDraft = { ports?: string; protocol?: string; comment?: string };

// come FirewallPorts, FirewallSource e FirewallComment in @nyra/protocol
const PORTS = /^\d{1,5}(:\d{1,5})?$/;
const SOURCE = /^[0-9A-Fa-f.:]{2,45}(\/\d{1,3})?$/;
const COMMENT = /^[\p{L}\p{N}][\p{L}\p{N} .,:()_/@+-]{0,59}$/u;

const ACTIONS = [
  { value: "allow", label: "Consenti" },
  { value: "limit", label: "Consenti con limite di tentativi" },
  { value: "deny", label: "Blocca" },
];

const PROTOCOLS = [
  { value: "tcp", label: "TCP" },
  { value: "udp", label: "UDP" },
  { value: "any", label: "TCP e UDP" },
];

function Choice({
  id,
  label,
  value,
  options,
  onChange,
}: {
  id: string;
  label: string;
  value: string;
  options: { value: string; label: string }[];
  onChange: (value: string) => void;
}) {
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {options.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  );
}

export function FirewallRuleDialog({
  draft,
  panelPorts,
  active,
  limits,
  onSubmit,
  onClose,
}: {
  draft: RuleDraft;
  panelPorts: number[];
  active: boolean;
  /** Il firewall sa limitare i tentativi di ogni indirizzo: firewalld no. */
  limits: boolean;
  /** Restituisce l'errore, null se è andata bene. */
  onSubmit: (payload: object) => Promise<string | null>;
  onClose: () => void;
}) {
  const [action, setAction] = useState("allow");
  const [protocol, setProtocol] = useState(draft.protocol ?? "tcp");
  const [ports, setPorts] = useState(draft.ports ?? "");
  const [source, setSource] = useState("");
  const [comment, setComment] = useState(draft.comment ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    // gli intervalli si scrivono anche con il trattino
    const wantedPorts = ports.replaceAll(" ", "").replace(/[-–]/, ":");
    const wantedSource = source.trim();
    const wantedComment = comment.trim();
    if (!wantedPorts && !wantedSource) return setError("Indica una porta, un indirizzo o entrambi.");
    if (wantedPorts && !PORTS.test(wantedPorts)) {
      return setError("La porta è un numero, o un intervallo come 3000-3010.");
    }
    if (wantedSource && !SOURCE.test(wantedSource)) {
      return setError("L'indirizzo è un IP come 203.0.113.7 o una rete come 203.0.113.0/24.");
    }
    if (wantedComment && !COMMENT.test(wantedComment)) {
      return setError("La descrizione può contenere lettere, numeri e . , : ( ) _ / @ + -");
    }
    setBusy(true);
    setError(null);
    const failure = await onSubmit({
      action,
      protocol: wantedPorts ? protocol : "any",
      ...(wantedPorts ? { ports: wantedPorts } : {}),
      ...(wantedSource ? { source: wantedSource } : {}),
      ...(wantedComment ? { comment: wantedComment } : {}),
    });
    setBusy(false);
    if (failure) setError(failure);
    else onClose();
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Nuova regola</DialogTitle>
          <DialogDescription>
            La porta {panelPorts.join(" e ")} è riservata al pannello di Nyra: resta sempre aperta,
            anche per gli indirizzi bloccati.
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <Choice id="fw-action" label="Azione" value={action} options={ACTIONS.filter((item) => limits || item.value !== "limit")} onChange={setAction} />
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-2">
              <Label htmlFor="fw-ports">Porta</Label>
              <Input
                id="fw-ports"
                value={ports}
                placeholder="8080 o 3000-3010, vuota per tutte"
                onChange={(event) => setPorts(event.target.value)}
              />
            </div>
            <Choice
              id="fw-protocol"
              label="Protocollo"
              value={protocol}
              options={PROTOCOLS}
              onChange={setProtocol}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="fw-source">Da quale indirizzo</Label>
            <Input
              id="fw-source"
              value={source}
              placeholder="Chiunque"
              onChange={(event) => setSource(event.target.value)}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="fw-comment">Descrizione</Label>
            <Input
              id="fw-comment"
              value={comment}
              maxLength={60}
              placeholder="Facoltativa"
              onChange={(event) => setComment(event.target.value)}
            />
          </div>
          {active && action === "deny" ? (
            <p className="text-xs text-muted-foreground">
              Avrai un minuto per controllare e confermare, altrimenti la regola si toglie da sola.
            </p>
          ) : null}
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={busy}>
              {busy ? "Aggiungo…" : "Aggiungi"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
