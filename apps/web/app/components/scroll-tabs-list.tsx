import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";
import { TabsList } from "~/components/ui/tabs";
import { cn } from "~/lib/utils";

const FADE = "2.5rem";

/** Schede su una riga sola: se non ci stanno, i bordi sfumano e compaiono le
 * frecce al posto della barra di scorrimento. */
export function ScrollTabsList({ active, children }: { active: string; children: ReactNode }) {
  const list = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({ left: false, right: false });

  const measure = useCallback(() => {
    const element = list.current;
    if (!element) return;
    const left = element.scrollLeft > 1;
    const right = element.scrollLeft + element.clientWidth < element.scrollWidth - 1;
    setMore((old) => (old.left === left && old.right === right ? old : { left, right }));
  }, []);

  useEffect(() => {
    const element = list.current;
    if (!element) return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    for (const child of element.children) observer.observe(child);
    return () => observer.disconnect();
  }, [measure, children]);

  // solo in orizzontale: scrollIntoView sposterebbe anche la pagina
  useEffect(() => {
    const element = list.current;
    const tab = element?.querySelector<HTMLElement>('[data-state="active"]');
    if (!element || !tab) return;
    const box = element.getBoundingClientRect();
    const own = tab.getBoundingClientRect();
    element.scrollBy({ left: own.left + own.width / 2 - box.left - box.width / 2 });
  }, [active]);

  const arrow = (side: "left" | "right") => (
    // da tastiera le schede si raggiungono già con le frecce
    <button
      type="button"
      tabIndex={-1}
      aria-hidden="true"
      className={cn(
        "absolute inset-y-0 flex w-8 cursor-pointer items-center justify-center text-muted-foreground hover:text-foreground",
        side === "left" ? "left-0" : "right-0",
      )}
      onClick={() =>
        list.current?.scrollBy({
          left: (side === "left" ? -0.7 : 0.7) * list.current.clientWidth,
          behavior: "smooth",
        })
      }
    >
      {side === "left" ? <ChevronLeftIcon className="size-4" /> : <ChevronRightIcon className="size-4" />}
    </button>
  );

  const mask = `linear-gradient(to right, transparent ${more.left ? "1.5rem" : "0"}, #000 ${more.left ? FADE : "0"}, #000 calc(100% - ${more.right ? FADE : "0px"}), transparent calc(100% - ${more.right ? "1.5rem" : "0px"}))`;

  return (
    <div className="relative w-fit max-w-full rounded-lg bg-muted">
      <TabsList
        ref={list}
        onScroll={measure}
        className="flex w-auto max-w-full justify-start overflow-x-auto bg-transparent [scrollbar-width:none] *:flex-none [&::-webkit-scrollbar]:hidden"
        style={more.left || more.right ? { maskImage: mask, WebkitMaskImage: mask } : undefined}
      >
        {children}
      </TabsList>
      {more.left ? arrow("left") : null}
      {more.right ? arrow("right") : null}
    </div>
  );
}
