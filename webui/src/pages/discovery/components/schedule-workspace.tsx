import { useMemo, useRef, useState } from "react";
import { Loader2 } from "lucide-react";

import type { BangumiCandidate } from "@/api/discovery";
import { cn } from "@/lib/utils";

import {
  filterScheduleBangumis,
  groupBangumisByWeekday,
  ScheduleFilter,
} from "../discovery-options";
import { discoveryPosterGridClassName } from "../poster-grid";
import { BangumiPosterCard, type OpenDetail } from "./bangumi-poster-card";
import { BroadcastDayStrip } from "./broadcast-day-strip";
import {
  DiscoveryErrorState,
  EmptyDiscoveryState,
  PosterGridSkeleton,
} from "./discovery-state-views";

interface ScheduleWorkspaceProps {
  bangumis: BangumiCandidate[];
  activeWeekday: number;
  currentWeekday: number;
  loading: boolean;
  error: string;
  onActiveWeekdayChange: (weekday: number) => void;
  onRetry: () => void;
  onOpenDetail: OpenDetail;
}

const filters: { value: ScheduleFilter; label: string }[] = [
  { value: "all", label: "全部" },
  { value: "available", label: "可订阅" },
  { value: "subscribed", label: "已订阅" },
];

export function ScheduleWorkspace(props: ScheduleWorkspaceProps) {
  const [filter, setFilter] = useState<ScheduleFilter>("all");
  const scheduleScrollRef = useRef<HTMLDivElement>(null);
  const groups = useMemo(
    () => groupBangumisByWeekday(props.bangumis),
    [props.bangumis]
  );
  const counts = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(groups).map(([weekday, items]) => [
          Number(weekday),
          items.length,
        ])
      ),
    [groups]
  );
  const isMovie = props.activeWeekday === 7;
  const activeBangumis = groups[props.activeWeekday] ?? [];
  const visibleBangumis = filterScheduleBangumis(
    activeBangumis,
    isMovie ? "all" : filter
  );

  const changeActiveWeekday = (weekday: number) => {
    if (scheduleScrollRef.current) scheduleScrollRef.current.scrollTop = 0;
    props.onActiveWeekdayChange(weekday);
  };

  return (
    <section className="flex min-h-0 flex-1 flex-col">
      <div className="grid flex-none grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-2 pb-3 sm:gap-x-2.5 sm:pb-3.5 lg:flex lg:items-center lg:gap-2.5">
        <BroadcastDayStrip
          activeWeekday={props.activeWeekday}
          counts={counts}
          onChange={changeActiveWeekday}
        />

        <div className="col-start-1 row-start-2 flex min-w-0 items-center gap-2 lg:col-auto lg:row-auto lg:ml-auto">
          {!isMovie && (
            <div
              className="inline-flex shrink-0 items-center rounded-xl border border-border/70 bg-muted/75 p-1 shadow-[0_1px_2px_rgba(15,23,42,0.04)] backdrop-blur-sm lg:h-11 lg:rounded-2xl"
              aria-label="筛选番剧"
            >
              {filters.map((item) => {
                const active = filter === item.value;
                return (
                  <button
                    key={item.value}
                    type="button"
                    className={cn(
                      "whitespace-nowrap rounded-lg px-2 py-1 text-xs font-medium transition-[color,background-color,box-shadow] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary min-[375px]:px-2.5 sm:px-3 lg:h-full lg:rounded-xl",
                      active
                        ? "bg-background font-semibold text-primary shadow-sm"
                        : "text-muted-foreground hover:text-foreground"
                    )}
                    aria-pressed={active}
                    onClick={() => setFilter(item.value)}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>
          )}

          {props.loading && props.bangumis.length > 0 && (
            <Loader2
              aria-label="正在更新列表"
              className="h-4 w-4 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none"
            />
          )}
        </div>
      </div>

      <div
        ref={scheduleScrollRef}
        className="min-h-0 flex-1 overflow-y-auto pt-1"
      >
        {props.error && props.bangumis.length > 0 && (
          <div
            role="status"
            className="mb-4 rounded-xl border border-destructive/20 bg-destructive/5 px-4 py-2.5 text-sm text-destructive"
          >
            刷新失败，仍显示上一次结果。{props.error}
          </div>
        )}
        {props.loading && props.bangumis.length === 0 ? (
          <PosterGridSkeleton />
        ) : props.error && props.bangumis.length === 0 ? (
          <DiscoveryErrorState
            description={props.error}
            onRetry={props.onRetry}
          />
        ) : visibleBangumis.length === 0 ? (
          <EmptyDiscoveryState
            title={
              activeBangumis.length === 0
                ? isMovie
                  ? "本季暂无剧场版"
                  : "这一天暂无放送"
                : "没有符合筛选条件的番剧"
            }
            description={
              activeBangumis.length === 0
                ? "可以切换到其他放送日，或使用上方搜索查找番剧。"
                : "切换到“全部”即可重新查看这一天的完整放送表。"
            }
          />
        ) : (
          <div className={`${discoveryPosterGridClassName} pb-8`}>
            {visibleBangumis.map((item) => (
              <BangumiPosterCard
                key={item.bangumiID}
                item={item}
                onOpenDetail={props.onOpenDetail}
              />
            ))}
          </div>
        )}
      </div>
    </section>
  );
}
