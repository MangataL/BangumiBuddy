import { Check, Download, Plus } from "lucide-react";

import type { BangumiCandidate } from "@/api/discovery";
import { cn } from "@/lib/utils";

import { formatDate, isMovieBangumi } from "../discovery-options";
import { DiscoveryBangumiCard } from "./discovery-bangumi-card";

export type OpenDetail = (
  item: BangumiCandidate,
  showOverview?: boolean
) => void;

export function BangumiPosterCard({
  item,
  onOpenDetail,
  showDate,
}: {
  item: BangumiCandidate;
  onOpenDetail: OpenDetail;
  showDate?: boolean;
}) {
  const isMovie = isMovieBangumi(item);
  const subscribedCount = item.subscribedGroupCount ?? 0;
  const subscribed = !isMovie && subscribedCount > 0;
  const unavailable = item.releaseGroupsKnownEmpty && !subscribed;
  const action = isMovie ? "查看资源" : "选择字幕组";
  const Icon = subscribed ? Check : isMovie ? Download : Plus;

  const episodes =
    !isMovie && item.episodeTotalText
      ? /^\d+$/.test(item.episodeTotalText)
        ? `全 ${item.episodeTotalText} 集`
        : item.episodeTotalText
      : "";
  const dateText = showDate && item.airStartDate ? formatDate(item.airStartDate) : "";

  return (
    <DiscoveryBangumiCard
      item={item}
      muted={unavailable}
      onOpenDetail={onOpenDetail}
      meta={
        dateText || episodes ? (
          <p className="mt-0.5 truncate text-[11px] tabular-nums text-muted-foreground">
            {[dateText, episodes].filter(Boolean).join(" · ")}
          </p>
        ) : null
      }
    >
      <button
        type="button"
        title={unavailable ? "暂无资源" : subscribed ? "管理字幕组" : action}
        aria-label={
          unavailable ? `${item.name} 暂无资源` : `为 ${item.name} ${action}`
        }
        aria-haspopup="dialog"
        disabled={unavailable}
        className={cn(
          "absolute z-10 flex items-center justify-center focus-visible:outline-none",
          "transition-transform duration-150 active:scale-95 motion-reduce:transform-none motion-reduce:transition-none [&:focus-visible>span]:ring-2 [&:focus-visible>span]:ring-white",
          subscribed || unavailable
            ? "left-2 top-2"
            : "discovery-poster__action bottom-2 right-2"
        )}
        onClick={() => onOpenDetail(item)}
      >
        <span
          className={cn(
            "inline-flex items-center justify-center gap-1 rounded-full text-[11px] font-semibold tracking-tight text-white shadow-sm ring-1 ring-inset ring-white/20 backdrop-blur-md",
            subscribed
              ? "bg-emerald-600/90 py-1 pl-1.5 pr-2.5"
              : unavailable
                ? "bg-slate-900/70 px-2 py-1 font-medium text-white/90"
                : "size-7 bg-slate-950/55 hover:bg-primary hover:text-slate-950 sm:size-8 sm:bg-slate-950/75"
          )}
        >
          {!unavailable && (
            <Icon
              className={subscribed ? "size-3" : "size-4"}
              strokeWidth={2.5}
            />
          )}
          {unavailable ? (
            "暂无资源"
          ) : subscribed ? (
            `已订阅 ${subscribedCount} 组`
          ) : (
            <span className="sr-only">{action}</span>
          )}
        </span>
      </button>
    </DiscoveryBangumiCard>
  );
}
