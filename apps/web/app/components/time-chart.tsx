import { useEffect, useId, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { ChartLineIcon, TableIcon } from "lucide-react";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";

export type ChartSeries = {
  name: string;
  /** Uno per ogni istante; null dove il dato manca. */
  values: Array<number | null>;
  /** Valori mostrati solo leggendo un punto, come il picco di una media. */
  extra?: { name: string; values: Array<number | null> };
};

const HEIGHT = 180;
const TOP = 10;
const BOTTOM = 22;
const LEFT = 60;
const RIGHT = 10;

/** I colori seguono l'ordine delle serie: vedi --series-* in app.css. */
const color = (index: number) => `var(--series-${(index % 8) + 1})`;

/** Un massimo tondo per l'asse. base è 1024 per i byte. */
export function niceMax(value: number, base = 1000): number {
  if (value <= 0) return 1;
  const unit = base === 1024 && value >= 1024 ? 1024 ** Math.floor(Math.log(value) / Math.log(1024)) : 1;
  const scaled = value / unit;
  const power = 10 ** Math.floor(Math.log10(scaled));
  const step = [1, 2, 4, 5, 10].find((item) => scaled <= item * power) ?? 10;
  return step * power * unit;
}

function timeLabel(at: number, span: number): string {
  const date = new Date(at * 1000);
  if (span <= 600) return date.toLocaleTimeString("it-IT");
  if (span <= 2 * 86_400) {
    return date.toLocaleTimeString("it-IT", { hour: "2-digit", minute: "2-digit" });
  }
  return date.toLocaleDateString("it-IT", { day: "numeric", month: "short" });
}

const fullTime = (at: number, span: number) =>
  new Date(at * 1000).toLocaleString("it-IT", {
    dateStyle: "medium",
    timeStyle: span <= 600 ? "medium" : "short",
  });

const timeAt = (times: number[], index: number) => times[index] ?? 0;

/** Spezza la linea dove manca un dato o il pannello era spento. */
function segments(times: number[], values: Array<number | null>, step: number): number[][] {
  const out: number[][] = [];
  let current: number[] = [];
  values.forEach((value, index) => {
    if (value === null || (index > 0 && timeAt(times, index) - timeAt(times, index - 1) > step * 2.5)) {
      if (current.length > 0) out.push(current);
      current = [];
    }
    if (value !== null) current.push(index);
  });
  if (current.length > 0) out.push(current);
  return out;
}

/** Un grafico nel tempo in una scheda, con la stessa cosa in tabella. */
export function TimeChart({
  title,
  description,
  times,
  step,
  series,
  format,
  max,
  atLeast = 0,
  binary = false,
  limit,
  start,
  end,
  empty = "Ancora nessun dato: il primo punto arriva tra poco.",
}: {
  title: string;
  description?: string;
  /** In secondi, in ordine. */
  times: number[];
  /** Secondi tra un punto e l'altro. */
  step: number;
  series: ChartSeries[];
  format: (value: number) => string;
  /** Massimo dell'asse; senza, segue i dati. */
  max?: number;
  /** L'asse arriva almeno qui: così un sito fermo non sembra agitato. */
  atLeast?: number;
  /** I valori sono byte. */
  binary?: boolean;
  limit?: { name: string; value: number };
  /** L'intervallo mostrato, anche dove non ci sono dati. */
  start?: number;
  end?: number;
  empty?: string;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(600);
  const [hovered, setHovered] = useState<number | null>(null);
  const [table, setTable] = useState(false);
  const titleId = useId();

  useEffect(() => {
    const element = box.current;
    if (!element) return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setWidth(Math.max(240, entry.contentRect.width));
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [table, times.length === 0]);

  const count = times.length;
  const active = hovered !== null && hovered < count ? hovered : null;
  const first = start ?? times[0] ?? 0;
  const last = Math.max(end ?? times[count - 1] ?? 1, first + 1);
  const span = last - first;
  const highest = series.reduce(
    (top, item) => item.values.reduce<number>((peak, value) => Math.max(peak, value ?? 0), top),
    0,
  );
  const ceiling = max ?? niceMax(Math.max(highest, limit?.value ?? 0, atLeast / 1.05) * 1.05, binary ? 1024 : 1000);
  const plotWidth = width - LEFT - RIGHT;
  const plotHeight = HEIGHT - TOP - BOTTOM;
  const x = (at: number) => LEFT + ((at - first) / span) * plotWidth;
  const xOf = (index: number) => x(timeAt(times, index));
  const y = (value: number) => TOP + (1 - Math.min(value, ceiling) / ceiling) * plotHeight;
  const path = (indexes: number[], values: Array<number | null>) =>
    indexes
      .map((index, i) => `${i ? "L" : "M"}${xOf(index).toFixed(1)},${y(values[index] ?? 0).toFixed(1)}`)
      .join("");
  const ticks = Math.max(2, Math.min(6, Math.floor(plotWidth / 100)));

  const point = (event: PointerEvent) => {
    if (count === 0 || !box.current) return;
    const at = first + ((event.clientX - box.current.getBoundingClientRect().left - LEFT) / plotWidth) * span;
    let nearest = 0;
    times.forEach((time, index) => {
      if (Math.abs(time - at) < Math.abs(timeAt(times, nearest) - at)) nearest = index;
    });
    setHovered(nearest);
  };
  const move = (event: KeyboardEvent) => {
    const change = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
    if (event.key === "Escape") setHovered(null);
    if (!change || count === 0) return;
    event.preventDefault();
    setHovered(Math.max(0, Math.min(count - 1, (active ?? count) + change)));
  };

  const read = (value: number | null | undefined) => (value === null || value === undefined ? "—" : format(value));
  const columns = series.flatMap((item) => (item.extra ? [item, item.extra] : [item]));

  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle id={titleId}>{title}</CardTitle>
        {description ? <CardDescription>{description}</CardDescription> : null}
        <CardAction>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={table ? `${title}: mostra il grafico` : `${title}: mostra la tabella`}
            title={table ? "Mostra il grafico" : "Mostra la tabella"}
            onClick={() => setTable(!table)}
          >
            {table ? <ChartLineIcon /> : <TableIcon />}
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        {count === 0 ? (
          <p className="flex h-45 items-center justify-center text-sm text-muted-foreground">{empty}</p>
        ) : table ? (
          <div className="max-h-72 overflow-y-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Quando</TableHead>
                  {columns.map((item) => (
                    <TableHead key={item.name} className="text-right">{item.name}</TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {times
                  .map((at, index) => (
                    <TableRow key={at}>
                      <TableCell>{fullTime(at, span)}</TableCell>
                      {columns.map((item) => (
                        <TableCell key={item.name} className="text-right tabular-nums">
                          {read(item.values[index])}
                        </TableCell>
                      ))}
                    </TableRow>
                  ))
                  .reverse()}
              </TableBody>
            </Table>
          </div>
        ) : (
          <>
            {series.length > 1 ? (
              <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                {series.map((item, index) => (
                  <li key={item.name} className="flex items-center gap-1.5">
                    <span className="h-0.5 w-3.5 rounded-full" style={{ background: color(index) }} />
                    {item.name}
                  </li>
                ))}
              </ul>
            ) : null}
            <div
              ref={box}
              className="relative rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
              tabIndex={0}
              role="group"
              aria-labelledby={titleId}
              aria-description="Usa le frecce per leggere i valori"
              onPointerMove={point}
              onPointerDown={point}
              onPointerLeave={() => setHovered(null)}
              onBlur={() => setHovered(null)}
              onKeyDown={move}
            >
              <svg width="100%" height={HEIGHT} viewBox={`0 0 ${width} ${HEIGHT}`} aria-hidden="true">
                {[0, 0.5, 1].map((part) => (
                  <g key={part}>
                    <line
                      x1={LEFT}
                      x2={width - RIGHT}
                      y1={y(ceiling * part)}
                      y2={y(ceiling * part)}
                      stroke="var(--border)"
                    />
                    <text
                      x={LEFT - 8}
                      y={y(ceiling * part) + 4}
                      textAnchor="end"
                      className="fill-muted-foreground text-[11px] tabular-nums"
                    >
                      {format(ceiling * part)}
                    </text>
                  </g>
                ))}
                {Array.from({ length: ticks }, (_, index) => {
                  const at = first + (span * index) / (ticks - 1);
                  return (
                    <text
                      key={index}
                      x={x(at)}
                      y={HEIGHT - 6}
                      textAnchor={index === 0 ? "start" : index === ticks - 1 ? "end" : "middle"}
                      className="fill-muted-foreground text-[11px] tabular-nums"
                    >
                      {timeLabel(at, span)}
                    </text>
                  );
                })}
                {limit && limit.value <= ceiling ? (
                  <g>
                    <line
                      x1={LEFT}
                      x2={width - RIGHT}
                      y1={y(limit.value)}
                      y2={y(limit.value)}
                      stroke="var(--muted-foreground)"
                      strokeWidth={1.5}
                      strokeDasharray="6 4"
                    />
                    <text
                      x={width - RIGHT}
                      y={y(limit.value) + (y(limit.value) < TOP + 14 ? 14 : -5)}
                      textAnchor="end"
                      className="fill-muted-foreground text-[11px]"
                    >
                      {limit.name}: {format(limit.value)}
                    </text>
                  </g>
                ) : null}
                {series.map((item, index) =>
                  segments(times, item.values, step).map((indexes) => {
                    const from = indexes[0] ?? 0;
                    const to = indexes[indexes.length - 1] ?? from;
                    if (from === to) {
                      return (
                        <circle key={from} cx={xOf(from)} cy={y(item.values[from] ?? 0)} r={2.5} fill={color(index)} />
                      );
                    }
                    const line = path(indexes, item.values);
                    return (
                      <g key={from}>
                        {series.length === 1 ? (
                          <path
                            d={`${line}L${xOf(to)},${y(0)}L${xOf(from)},${y(0)}Z`}
                            fill={color(index)}
                            fillOpacity={0.1}
                          />
                        ) : null}
                        <path
                          d={line}
                          fill="none"
                          stroke={color(index)}
                          strokeWidth={2}
                          strokeLinejoin="round"
                          strokeLinecap="round"
                        />
                      </g>
                    );
                  }),
                )}
                {active !== null ? (
                  <g>
                    <line
                      x1={xOf(active)}
                      x2={xOf(active)}
                      y1={TOP}
                      y2={HEIGHT - BOTTOM}
                      stroke="var(--muted-foreground)"
                      strokeOpacity={0.6}
                    />
                    {series.map((item, index) => {
                      const value = item.values[active] ?? null;
                      return value === null ? null : (
                        <circle
                          key={item.name}
                          cx={xOf(active)}
                          cy={y(value)}
                          r={4}
                          fill={color(index)}
                          stroke="var(--card)"
                          strokeWidth={2}
                        />
                      );
                    })}
                  </g>
                ) : null}
              </svg>
              {active !== null ? (
                <div
                  role="status"
                  className="pointer-events-none absolute top-0 z-10 flex min-w-36 flex-col gap-1 rounded-md border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground shadow-overlay"
                  style={
                    xOf(active) > width / 2
                      ? { right: width - xOf(active) + 10 }
                      : { left: xOf(active) + 10 }
                  }
                >
                  <span className="text-muted-foreground">{fullTime(timeAt(times, active), span)}</span>
                  {series.map((item, index) => (
                    <span key={item.name} className="flex items-center gap-1.5">
                      <span className="h-0.5 w-3 shrink-0 rounded-full" style={{ background: color(index) }} />
                      <strong className="font-semibold">{read(item.values[active])}</strong>
                      <span className="text-muted-foreground">
                        {item.name}
                        {item.extra ? `, ${item.extra.name.toLowerCase()} ${read(item.extra.values[active])}` : ""}
                      </span>
                    </span>
                  ))}
                  {limit ? (
                    <span className="text-muted-foreground">
                      {limit.name}: {format(limit.value)}
                    </span>
                  ) : null}
                </div>
              ) : null}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
