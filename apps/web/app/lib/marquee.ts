import { useEffect, useRef, type PointerEvent, type RefObject } from "react";

/** Sotto questa distanza è un clic, non un trascinamento. */
const THRESHOLD_PX = 5;
/** Vicino ai bordi della finestra la pagina scorre da sola. */
const EDGE_PX = 40;

type Row = { name: string; top: number; bottom: number };

/** Selezione come nei file manager del computer: trascinando si disegna un
 * riquadro che seleziona le righe toccate, con un clic se ne sceglie una.
 * Ctrl (o Cmd) aggiunge e toglie, Maiusc estende.
 *
 * Le righe sono gli elementi con `data-entry` dentro `area`; `box` è il
 * riquadro, mosso senza passare da React perché cambia a ogni movimento. */
export function useMarquee(
  area: RefObject<HTMLElement | null>,
  box: RefObject<HTMLElement | null>,
  selected: Set<string>,
  setSelected: (names: Set<string>) => void,
) {
  const stop = useRef<(() => void) | null>(null);
  const anchor = useRef<string | null>(null);
  useEffect(() => () => stop.current?.(), []);

  const readRows = (): Row[] =>
    [...area.current!.querySelectorAll<HTMLElement>("[data-entry]")].map((row) => {
      const { top, bottom } = row.getBoundingClientRect();
      return { name: row.dataset.entry!, top: top + window.scrollY, bottom: bottom + window.scrollY };
    });

  const click = (target: Element, toggle: boolean, extend: boolean) => {
    if (target.closest("a, button")) return; // apre il file o la cartella
    const name = target.closest<HTMLElement>("[data-entry]")?.dataset.entry;
    if (!name) {
      if (!toggle && !extend) setSelected(new Set());
      return;
    }
    if (extend && anchor.current !== null) {
      const names = readRows().map((row) => row.name);
      const [from, to] = [names.indexOf(anchor.current), names.indexOf(name)].sort((a, b) => a - b) as [number, number];
      if (from >= 0) {
        setSelected(new Set(names.slice(from, to + 1)));
        return;
      }
    }
    anchor.current = name;
    const next = new Set(toggle ? selected : []);
    if (toggle && selected.has(name)) next.delete(name);
    else next.add(name);
    setSelected(next);
  };

  return (event: PointerEvent) => {
    const target = event.target as Element;
    // i menu aperti dalle righe sono figli di React ma non del riquadro
    if (event.button !== 0 || event.pointerType !== "mouse" || !area.current?.contains(target)) return;
    if (target.closest("[role=checkbox], [data-no-marquee]")) return;

    const toggle = event.ctrlKey || event.metaKey;
    const extend = event.shiftKey;
    const base = toggle || extend ? selected : new Set<string>();
    const start = { x: event.pageX, y: event.pageY };
    let pointer = { x: event.clientX, y: event.clientY };
    let rows: Row[] | null = null;
    let current = selected;
    let frame = 0;

    const draw = () => {
      const bounds = area.current?.getBoundingClientRect();
      if (!bounds || !box.current || !rows) return;
      const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max);
      const x = [start.x - window.scrollX, pointer.x].map((v) => clamp(v, bounds.left, bounds.right));
      const y = [start.y - window.scrollY, pointer.y].map((v) => clamp(v, bounds.top, bounds.bottom));
      const [left, right] = [Math.min(...x), Math.max(...x)];
      const [top, bottom] = [Math.min(...y), Math.max(...y)];
      Object.assign(box.current.style, {
        display: "block",
        left: `${left - bounds.left}px`,
        top: `${top - bounds.top}px`,
        width: `${right - left}px`,
        height: `${bottom - top}px`,
      });
      const next = new Set(base);
      for (const row of rows) {
        if (row.bottom - window.scrollY <= top || row.top - window.scrollY >= bottom) continue;
        if (toggle && base.has(row.name)) next.delete(row.name);
        else next.add(row.name);
      }
      if (next.size !== current.size || [...next].some((name) => !current.has(name))) {
        current = next;
        setSelected(next);
      }
    };
    const scroll = () => {
      const down = pointer.y - (window.innerHeight - EDGE_PX);
      const up = EDGE_PX - pointer.y;
      if (down > 0 || up > 0) {
        const before = window.scrollY;
        window.scrollBy(0, (down > 0 ? down : -up) / 3);
        if (window.scrollY !== before) draw();
      }
      frame = requestAnimationFrame(scroll);
    };
    const move = (moved: globalThis.PointerEvent) => {
      pointer = { x: moved.clientX, y: moved.clientY };
      if (!rows) {
        if (Math.hypot(moved.pageX - start.x, moved.pageY - start.y) < THRESHOLD_PX) return;
        rows = readRows();
        frame = requestAnimationFrame(scroll);
      }
      draw();
    };
    const finish = () => {
      stop.current = null;
      cancelAnimationFrame(frame);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", finish);
      window.removeEventListener("keydown", key);
      if (box.current) box.current.style.display = "none";
    };
    const up = () => {
      const dragged = rows !== null;
      finish();
      if (!dragged) {
        click(target, toggle, extend);
        return;
      }
      // il trascinamento può finire sul nome da cui è partito: non deve aprirlo
      const swallow = (clicked: MouseEvent) => {
        clicked.preventDefault();
        clicked.stopPropagation();
      };
      window.addEventListener("click", swallow, { capture: true, once: true });
      setTimeout(() => window.removeEventListener("click", swallow, { capture: true }));
    };
    const key = (pressed: KeyboardEvent) => {
      if (pressed.key !== "Escape") return;
      finish();
      setSelected(selected);
    };
    stop.current?.();
    stop.current = finish;
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", finish);
    window.addEventListener("keydown", key);
  };
}
