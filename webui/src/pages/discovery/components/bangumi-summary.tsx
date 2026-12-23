import { useState } from "react";
import { CalendarDays, ChevronDown } from "lucide-react";

import {
  getDiscoverySource,
  sourceLabels,
  type BangumiCandidate,
  type BangumiDetail,
  type DiscoverySource,
} from "@/api/discovery";
import { DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

import {
  formatDate,
  isMovieBangumi,
  weekdayOptions,
} from "../discovery-options";
import { PosterImage } from "./poster-image";

interface BangumiSummaryProps {
  item: BangumiCandidate;
  detail?: BangumiDetail;
  source: DiscoverySource;
  showOverview: boolean;
}

export function BangumiSummary({
  item,
  detail,
  source,
  showOverview,
}: BangumiSummaryProps) {
  const [expanded, setExpanded] = useState(false);
  const weekday = weekdayOptions.find((day) => day.value === item.weekday);
  const movie = isMovieBangumi(item);
  const schedule = movie
    ? "剧场版"
    : weekday
      ? weekday.label.replace("星期", "周") + "放送"
      : item.weekday === 8
        ? getDiscoverySource(source).unknownWeekdayLabel
        : "番剧";
  const start = detail?.airStartDate || item.airStartDate;
  const episodes = detail?.episodeTotalText || item.episodeTotalText;
  const name = detail?.name || item.name;
  const posterURL = item.posterURL || detail?.posterURL || "";

  return (
    <header className="relative isolate flex shrink-0 flex-col overflow-hidden border-b border-border/60 bg-muted/30 px-4 py-4 sm:px-6 sm:py-5">
      {posterURL && (
        <div
          aria-hidden
          className="pointer-events-none absolute inset-0 -z-10 overflow-hidden"
        >
          <img
            src={posterURL}
            alt=""
            className="h-full w-full scale-125 object-cover opacity-[0.16] blur-3xl saturate-150 dark:opacity-[0.24]"
          />
          <div className="absolute inset-0 bg-gradient-to-b from-background/45 via-background/75 to-background/95 dark:from-card/45 dark:via-card/75 dark:to-card/95" />
        </div>
      )}

      <div className="flex min-w-0 items-center gap-3.5 pr-9 sm:gap-4 sm:pr-10">
        <div className="w-[58px] shrink-0 overflow-hidden rounded-xl shadow-[0_8px_20px_-6px_rgba(15,23,42,0.32)] ring-1 ring-black/10 dark:ring-white/15 max-[359px]:w-12 sm:w-[72px]">
          <PosterImage src={posterURL} alt="" className="rounded-none" />
        </div>

        <div className="min-w-0 flex-1">
          <div className="mb-1.5 flex flex-wrap items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
            <span className="inline-flex items-center rounded-md border border-border/70 bg-background/80 px-2 py-0.5 text-foreground/90 backdrop-blur-sm">
              {sourceLabels[source]}
            </span>
            <span className="inline-flex items-center gap-1 rounded-md border border-border/60 bg-background/65 px-2 py-0.5 backdrop-blur-sm">
              {weekday && <CalendarDays className="size-3 text-primary" />}
              {schedule}
            </span>
          </div>

          <DialogTitle
            title={name}
            className="line-clamp-2 break-words text-[17px] font-bold leading-snug tracking-tight text-foreground sm:text-[19px]"
          >
            {name}
          </DialogTitle>

          <div className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs tabular-nums text-muted-foreground">
            {start && (
              <span>
                {formatDate(start)} {movie ? "上映" : "开播"}
              </span>
            )}
            {episodes && !movie && (
              <span>
                {/^\d+$/.test(episodes) ? `全 ${episodes} 集` : episodes}
              </span>
            )}
            {detail?.overview && (
              <button
                type="button"
                className="inline-flex items-center gap-0.5 rounded-sm font-medium text-sky-700 transition-colors hover:text-sky-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary dark:text-sky-300 dark:hover:text-sky-200"
                onClick={() => setExpanded(!expanded)}
                aria-expanded={expanded}
                aria-label="剧情简介"
              >
                {expanded ? "收起" : "简介"}
                <ChevronDown
                  className={cn(
                    "size-3.5 transition-transform duration-150 motion-reduce:transition-none",
                    expanded && "rotate-180"
                  )}
                />
              </button>
            )}
          </div>
        </div>
      </div>

      {detail?.overview && (expanded || showOverview) && (
        <div
          className={cn(
            "mt-3 border-t border-border/50 pt-2.5",
            !expanded && "hidden sm:block"
          )}
        >
          <p
            className={cn(
              "whitespace-pre-line break-words text-xs leading-relaxed text-muted-foreground",
              expanded
                ? "max-h-[16dvh] overflow-y-auto overscroll-contain pr-1 sm:max-h-36"
                : "sm:line-clamp-2"
            )}
          >
            {detail.overview}
          </p>
        </div>
      )}
    </header>
  );
}
