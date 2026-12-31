import { Button } from "~/components/ui/button";

/** I periodi tra cui scegliere, sopra ai grafici che ne dipendono. */
export function RangePicker<T extends string>({
  ranges,
  value,
  onChange,
}: {
  ranges: ReadonlyArray<{ value: T; label: string }>;
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div className="flex flex-wrap gap-2" role="group" aria-label="Periodo">
      {ranges.map((range) => (
        <Button
          key={range.value}
          size="sm"
          variant={range.value === value ? "default" : "outline"}
          aria-pressed={range.value === value}
          onClick={() => onChange(range.value)}
        >
          {range.label}
        </Button>
      ))}
    </div>
  );
}
