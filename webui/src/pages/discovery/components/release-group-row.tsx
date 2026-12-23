import { useId } from "react";
import { Check, ChevronRight, Loader2, Plus } from "lucide-react";

import type { ReleaseGroupCandidate } from "@/api/discovery";
import { cn } from "@/lib/utils";

import { formatDate } from "../discovery-options";

export function GroupInfo({
  group,
  isMovie,
  inList = false,
}: {
  group: ReleaseGroupCandidate;
  isMovie: boolean;
  inList?: boolean;
}) {
  const date = formatDate(group.updatedAt);
  const shortDate = date.startsWith(new Date().getFullYear() + "/")
    ? date.slice(5)
    : date;
  const latest = inList && !isMovie ? group.latestEpisode : undefined;
  const hasSecondary = Boolean(group.resourceCount || shortDate);
  if (!latest && !hasSecondary) return null;

  return (
    <span className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs font-normal leading-4 tabular-nums text-muted-foreground">
      {!!latest && (
        <span className="inline-flex items-center rounded-md bg-primary/10 px-1.5 py-0.5 text-[11px] font-semibold leading-tight text-sky-700 dark:bg-primary/15 dark:text-sky-300">
          第 {latest} 集
        </span>
      )}
      {hasSecondary && (
        <span className="inline-flex flex-wrap items-center gap-x-1.5">
          {!!group.resourceCount && (
            <span className={cn(latest && shortDate && "max-[399px]:hidden")}>
              {group.resourceCount} 条资源
            </span>
          )}
          {shortDate && (
            <time
              dateTime={group.updatedAt}
              title={date}
              className={cn(
                "whitespace-nowrap",
                Boolean(group.resourceCount) &&
                  (latest
                    ? "min-[400px]:before:mr-1.5 min-[400px]:before:text-muted-foreground/45 min-[400px]:before:content-['·']"
                    : "before:mr-1.5 before:text-muted-foreground/45 before:content-['·']")
              )}
            >
              {shortDate} 更新
            </time>
          )}
        </span>
      )}
    </span>
  );
}

interface ReleaseGroupActionProps {
  group: ReleaseGroupCandidate;
  parsing: boolean;
  onSubscribe: (group: ReleaseGroupCandidate) => void;
  onViewSubscription: (id: string) => void;
}

export function ReleaseGroupAction({
  group,
  parsing,
  onSubscribe,
  onViewSubscription,
}: ReleaseGroupActionProps) {
  const { subscribed, subscriptionID } = group;
  const Icon = subscribed ? Check : parsing ? Loader2 : Plus;
  return (
    <button
      type="button"
      aria-label={
        subscribed ? `查看 ${group.name} 的订阅` : `订阅字幕组 ${group.name}`
      }
      aria-busy={parsing}
      className={cn(
        "inline-flex h-8 shrink-0 items-center justify-center gap-1 rounded-lg border px-2.5 text-xs font-semibold transition-[color,background-color,border-color,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-[0.97] disabled:pointer-events-none motion-reduce:transform-none motion-reduce:transition-none sm:px-3",
        subscribed
          ? "border-emerald-500/30 bg-emerald-500/12 text-emerald-700 [@media(hover:hover)]:hover:bg-emerald-500/20 dark:border-emerald-400/25 dark:bg-emerald-400/15 dark:text-emerald-300 dark:[@media(hover:hover)]:hover:bg-emerald-400/25"
          : "border-border/90 bg-background text-foreground shadow-[0_1px_2px_rgba(15,23,42,0.04)] [@media(hover:hover)]:hover:border-primary/60 [@media(hover:hover)]:hover:bg-primary/10 [@media(hover:hover)]:hover:text-sky-700 dark:[@media(hover:hover)]:hover:text-sky-300"
      )}
      disabled={parsing || (subscribed && !subscriptionID)}
      onClick={() => {
        if (!subscribed) onSubscribe(group);
        else if (subscriptionID) onViewSubscription(subscriptionID);
      }}
    >
      <Icon
        className={cn(
          "size-3.5",
          parsing && "animate-spin motion-reduce:animate-none"
        )}
      />
      {subscribed ? "已订阅" : parsing ? "解析中" : "订阅"}
    </button>
  );
}

interface ReleaseGroupRowProps extends ReleaseGroupActionProps {
  isMovie: boolean;
  onOpen: (button: HTMLButtonElement) => void;
}

export function ReleaseGroupRow({
  isMovie,
  onOpen,
  ...action
}: ReleaseGroupRowProps) {
  const { group } = action;
  const description = useId();
  return (
    <li
      className={cn(
        "flex items-center gap-2 rounded-xl border px-3 transition-[background-color,border-color] duration-150 sm:px-3.5",
        group.subscribed
          ? "border-emerald-500/25 bg-emerald-500/[0.05] [@media(hover:hover)]:hover:border-emerald-500/35 [@media(hover:hover)]:hover:bg-emerald-500/[0.08] dark:border-emerald-400/20 dark:bg-emerald-400/[0.07]"
          : "border-border/55 bg-background/60 [@media(hover:hover)]:hover:border-border [@media(hover:hover)]:hover:bg-muted/45"
      )}
    >
      <button
        type="button"
        aria-label={`查看 ${group.name} 的资源`}
        aria-describedby={description}
        onClick={(e) => onOpen(e.currentTarget)}
        className="discovery-group flex min-h-[58px] min-w-0 flex-1 items-center justify-between gap-2 py-2.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-primary sm:min-h-[62px]"
      >
        <span className="min-w-0 flex-1">
          <span className="discovery-group__name block break-words text-[14px] font-semibold leading-5 text-foreground transition-colors duration-150 sm:text-[14.5px]">
            {group.name}
          </span>
          <span id={description}>
            <GroupInfo group={group} isMovie={isMovie} inList />
          </span>
        </span>
        <ChevronRight className="discovery-group__chevron size-4 shrink-0 text-muted-foreground/55 transition-[transform,opacity] duration-150" />
      </button>
      {!isMovie && <ReleaseGroupAction {...action} />}
    </li>
  );
}
