import { Clapperboard } from "lucide-react";

import { cn } from "@/lib/utils";
import { weekdayOptions } from "../discovery-options";

interface BroadcastDayStripProps {
  activeWeekday: number;
  counts: Record<number, number>;
  onChange: (weekday: number) => void;
}

export function BroadcastDayStrip({
  activeWeekday,
  counts,
  onChange,
}: BroadcastDayStripProps) {
  return (
    <>
      <div
        role="group"
        aria-label="按放送日筛选"
        className="col-span-2 grid min-w-0 grid-cols-7 gap-0.5 rounded-2xl border border-border/70 bg-card/85 p-1 shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm sm:gap-1 lg:col-span-1 lg:flex-1"
      >
        {weekdayOptions.map(({ value, label }) => {
          const selected = value === activeWeekday;
          const count = counts[value] ?? 0;
          return (
            <button
              key={value}
              type="button"
              aria-pressed={selected}
              aria-label={`${label}，${count} 部`}
              onClick={() => onChange(value)}
              className={cn(
                "relative flex min-h-11 min-w-0 flex-col items-center justify-center gap-0.5 rounded-xl text-xs font-semibold transition-[color,background-color,box-shadow,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-[0.97] motion-reduce:transform-none motion-reduce:transition-none sm:text-[13px] lg:min-h-9 lg:flex-row lg:gap-1.5",
                selected
                  ? "bg-gradient-to-r from-primary to-blue-500 text-white shadow-sm shadow-primary/20"
                  : "text-muted-foreground hover:bg-muted/80 hover:text-foreground"
              )}
            >
              <span className="whitespace-nowrap">
                {label.replace("星期", "周")}
              </span>
              <span
                className={cn(
                  "text-[11px] font-medium leading-4 tabular-nums",
                  selected ? "text-white/90" : "opacity-65"
                )}
              >
                {count}
              </span>
            </button>
          );
        })}
      </div>

      <div className="col-start-2 row-start-2 flex items-center gap-1.5 lg:col-auto lg:row-auto">
        {[8, 7].map((value) => {
          const count = counts[value] ?? 0;
          const selected = activeWeekday === value;
          if (value === 8 && !count && !selected) return null;
          const label = value === 7 ? "剧场版" : "其他";
          return (
            <button
              key={value}
              type="button"
              aria-label={`${label}，${count} 部`}
              aria-pressed={selected}
              className={cn(
                "flex h-9 items-center justify-center gap-1.5 whitespace-nowrap rounded-xl border px-2.5 text-xs font-semibold transition-[color,background-color,border-color,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-[0.97] motion-reduce:transform-none motion-reduce:transition-none sm:px-3 lg:h-11 lg:rounded-2xl lg:text-[13px]",
                selected
                  ? "border-transparent bg-gradient-to-r from-primary to-blue-500 text-white shadow-sm shadow-primary/20"
                  : "border-border/70 bg-card/85 text-muted-foreground shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm hover:bg-muted/80 hover:text-foreground"
              )}
              onClick={() => onChange(value)}
            >
              {value === 7 && (
                <Clapperboard
                  className={cn(
                    "hidden size-3.5 sm:block",
                    selected ? "text-white" : "text-primary"
                  )}
                />
              )}
              <span>{label}</span>
              <span
                className={cn(
                  "hidden text-[11px] font-medium tabular-nums min-[375px]:inline",
                  selected ? "text-white/90" : "opacity-65"
                )}
              >
                {count}
              </span>
            </button>
          );
        })}
      </div>
    </>
  );
}
