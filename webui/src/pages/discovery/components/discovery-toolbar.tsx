import { RefreshCw, Search, Sparkles, X } from "lucide-react";

import {
  discoverySources,
  type DiscoverySource,
  type Season,
} from "@/api/discovery";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";

import { seasonOptions } from "../discovery-options";

interface DiscoveryToolbarProps {
  source: DiscoverySource;
  year: number;
  season: Season;
  query: string;
  loading: boolean;
  onSourceChange: (source: DiscoverySource) => void;
  onYearChange: (year: number) => void;
  onSeasonChange: (season: Season) => void;
  onQueryChange: (query: string) => void;
  onSearch: () => void;
  onClear: () => void;
  onRefresh: () => void;
}

const years = Array.from(
  { length: 16 },
  (_, index) => new Date().getFullYear() + 1 - index
);

export function DiscoveryToolbar(props: DiscoveryToolbarProps) {
  return (
    <header className="flex flex-none flex-col gap-2.5 lg:flex-row lg:items-center lg:justify-between lg:gap-4">
      <div className="flex items-center justify-between gap-2 lg:justify-start lg:gap-4">
        <div className="flex items-center gap-3 sm:gap-4">
          <h1 className="sr-only lg:not-sr-only lg:flex lg:items-center lg:gap-2 lg:text-2xl lg:font-bold lg:tracking-tight">
            <Sparkles className="h-5 w-5 text-primary" />
            <span className="anime-gradient-text">发现</span>
          </h1>
          <div
            role="group"
            aria-label="发现来源"
            className="inline-flex items-center rounded-xl border border-border/70 bg-muted/75 p-1 shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm"
          >
            {discoverySources.map((spec) => {
              const active = props.source === spec.id;
              return (
                <button
                  key={spec.id}
                  type="button"
                  aria-label={spec.label}
                  aria-pressed={active}
                  onClick={() => props.onSourceChange(spec.id)}
                  className={cn(
                    "rounded-lg px-2.5 py-1 text-xs font-semibold transition-[color,background-color,box-shadow,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-[0.97] motion-reduce:transform-none motion-reduce:transition-none sm:px-3.5 sm:py-1.5 sm:text-[13px]",
                    active
                      ? "bg-background text-primary shadow-sm"
                      : "text-muted-foreground hover:text-foreground"
                  )}
                >
                  {spec.compactPrefix ? (
                    <>
                      {spec.compactPrefix}
                      <span className="hidden min-[380px]:inline">
                        {spec.compactSuffix}
                      </span>
                    </>
                  ) : (
                    spec.label
                  )}
                </button>
              );
            })}
          </div>
        </div>

        <div className="flex items-center gap-1.5 lg:hidden">
          <SeasonControls
            year={props.year}
            season={props.season}
            loading={props.loading}
            onYearChange={props.onYearChange}
            onSeasonChange={props.onSeasonChange}
            onRefresh={props.onRefresh}
          />
        </div>
      </div>

      <div className="flex min-w-0 flex-1 items-center gap-2 lg:justify-end">
        <form
          role="search"
          className="relative flex min-w-0 flex-1 lg:max-w-[340px] xl:max-w-[380px]"
          onSubmit={(event) => {
            event.preventDefault();
            props.onSearch();
          }}
        >
          <Search className="pointer-events-none absolute left-3 top-1/2 z-10 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={props.query}
            aria-label="搜索番剧和资源"
            placeholder="搜索番剧或资源"
            className={cn(
              "h-10 rounded-xl border-border/75 bg-card/90 pl-9 text-sm shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm transition-colors placeholder:text-muted-foreground/75 focus-visible:border-primary/50 focus-visible:bg-card focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-primary focus-visible:ring-offset-0",
              props.query ? "pr-[92px]" : "pr-[60px]"
            )}
            onChange={(event) => props.onQueryChange(event.target.value)}
          />
          <div className="absolute inset-y-1 right-1 z-10 flex items-center gap-0.5">
            {props.query && (
              <button
                type="button"
                aria-label="清空搜索"
                className="flex size-8 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary"
                onClick={props.onClear}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
            <button
              type="submit"
              aria-label="搜索"
              className="flex h-8 items-center justify-center rounded-lg bg-primary/12 px-2.5 text-xs font-semibold text-sky-700 transition-[color,background-color,transform] duration-150 hover:bg-primary hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-95 motion-reduce:transform-none dark:bg-primary/15 dark:text-sky-300 dark:hover:bg-primary dark:hover:text-slate-950"
            >
              搜索
            </button>
          </div>
        </form>

        <div className="hidden items-center gap-1.5 lg:flex">
          <SeasonControls
            year={props.year}
            season={props.season}
            loading={props.loading}
            onYearChange={props.onYearChange}
            onSeasonChange={props.onSeasonChange}
            onRefresh={props.onRefresh}
          />
        </div>
      </div>
    </header>
  );
}

function SeasonControls({
  year,
  season,
  loading,
  onYearChange,
  onSeasonChange,
  onRefresh,
}: {
  year: number;
  season: Season;
  loading: boolean;
  onYearChange: (year: number) => void;
  onSeasonChange: (season: Season) => void;
  onRefresh: () => void;
}) {
  return (
    <>
      <div className="inline-flex items-center rounded-xl border border-border/75 bg-card/90 shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm">
        <Select
          value={String(year)}
          onValueChange={(value) => onYearChange(Number(value))}
        >
          <SelectTrigger
            aria-label="选择年份"
            className="h-9 w-[72px] rounded-l-xl rounded-r-none border-0 bg-transparent px-2.5 text-xs font-medium tabular-nums shadow-none focus:ring-1 focus:ring-inset focus:ring-primary focus:ring-offset-0 sm:h-10 sm:w-[82px] sm:text-sm"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {years.map((item) => (
              <SelectItem key={item} value={String(item)}>
                {item}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <span aria-hidden className="h-4 w-px bg-border/80" />
        <Select
          value={season}
          onValueChange={(value) => onSeasonChange(value as Season)}
        >
          <SelectTrigger
            aria-label="选择季度"
            className="h-9 w-[66px] rounded-l-none rounded-r-xl border-0 bg-transparent px-2.5 text-xs font-medium shadow-none focus:ring-1 focus:ring-inset focus:ring-primary focus:ring-offset-0 sm:h-10 sm:w-[76px] sm:text-sm"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {seasonOptions.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <Button
        type="button"
        variant="outline"
        size="icon"
        className="h-9 w-9 shrink-0 rounded-xl border-border/75 bg-card/90 shadow-[0_1px_2px_rgba(15,23,42,0.04)] transition-[color,background-color,transform] duration-150 hover:bg-muted active:scale-95 motion-reduce:transform-none sm:h-10 sm:w-10"
        disabled={loading}
        onClick={onRefresh}
        aria-label="刷新当前内容"
        title="刷新"
      >
        <RefreshCw
          className={cn(
            "h-4 w-4 text-muted-foreground",
            loading && "animate-spin text-primary motion-reduce:animate-none"
          )}
        />
      </Button>
    </>
  );
}
