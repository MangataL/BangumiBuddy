import { useLayoutEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowLeft, Captions, Search, X } from "lucide-react";

import type {
  BangumiCandidate,
  BangumiDetail,
  DiscoverySource,
  ReleaseGroupCandidate,
  ResourceCandidate,
} from "@/api/discovery";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { cn, preventRadixDismissOnSonnerInteract } from "@/lib/utils";
import { extractErrorMessage } from "@/utils/error";

import { isMovieBangumi } from "../discovery-options";
import { orderReleaseGroups } from "../release-group-state";
import { BangumiSummary } from "./bangumi-summary";
import {
  DiscoveryErrorState,
  SourceAlternative,
} from "./discovery-state-views";
import { GroupResources } from "./group-resources";
import {
  GroupInfo,
  ReleaseGroupAction,
  ReleaseGroupRow,
} from "./release-group-row";

interface BangumiInspectorProps {
  source: DiscoverySource;
  item: BangumiCandidate;
  showOverview: boolean;
  detail?: BangumiDetail;
  error: Error | null;
  parsingGroupID?: string;
  onClose: () => void;
  onSearchElsewhere: (source: DiscoverySource) => void;
  onRetry: () => void;
  onAddGroup: (group: ReleaseGroupCandidate) => void;
  onViewSubscription: (id: string) => void;
  onAddResource: (resource: ResourceCandidate) => void;
}

export function BangumiInspector(props: BangumiInspectorProps) {
  const { item, source, detail } = props;
  const [activeID, setActiveID] = useState<string>();
  const back = useRef<HTMLButtonElement>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const orderedGroups = detail ? orderReleaseGroups(detail.releaseGroups) : [];
  const active = orderedGroups.find((group) => group.groupID === activeID);
  const viewedGroupID = active?.groupID;
  const isMovie = isMovieBangumi(item);
  const label = isMovie ? "资源组" : "字幕组";

  // The list stays mounted so that returning from a long release history
  // preserves both the query and the exact scroll position.
  useLayoutEffect(() => {
    if (viewedGroupID) {
      back.current?.focus({ preventScroll: true });
    } else if (trigger.current) {
      trigger.current.focus({ preventScroll: true });
      trigger.current = null;
    }
  }, [viewedGroupID]);

  return (
    <Dialog.Root open onOpenChange={(open) => !open && props.onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 flex items-end justify-center bg-slate-950/35 backdrop-blur-[3px] motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-150 md:items-stretch md:justify-end">
          <Dialog.Content
            className="relative flex h-[92dvh] w-full min-w-0 flex-col overflow-hidden rounded-t-[24px] border-t border-border/75 bg-card text-card-foreground shadow-[-16px_0_48px_-16px_rgba(15,23,42,0.38)] outline-none motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-250 motion-safe:[animation-timing-function:cubic-bezier(0.32,0.72,0,1)] motion-safe:slide-in-from-bottom-6 dark:border-white/10 md:h-full md:w-[min(92vw,34rem)] md:rounded-l-[24px] md:rounded-tr-none md:border-l md:border-t-0 md:motion-safe:slide-in-from-bottom-0 md:motion-safe:slide-in-from-right-8"
            onInteractOutside={preventRadixDismissOnSonnerInteract}
            onOpenAutoFocus={(event) => {
              opener.current =
                document.activeElement instanceof HTMLElement
                  ? document.activeElement
                  : null;
              event.preventDefault();
              if (event.target instanceof HTMLElement) event.target.focus();
            }}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              opener.current?.focus({ preventScroll: true });
            }}
          >
            <Dialog.Description className="sr-only">
              {isMovie
                ? "按组查看资源"
                : "点击字幕组名称查看资源，或直接订阅。"}
            </Dialog.Description>
            <Dialog.Close
              aria-label="关闭番剧详情"
              className="absolute right-3.5 top-3.5 z-20 inline-flex size-8 items-center justify-center rounded-full bg-background/70 text-muted-foreground backdrop-blur-sm transition-[color,background-color,transform] duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-95 motion-reduce:transform-none sm:right-4 sm:top-4"
            >
              <X className="size-4" />
            </Dialog.Close>

            <BangumiSummary
              item={item}
              detail={detail}
              source={source}
              showOverview={props.showOverview}
            />

            <GroupDirectory
              {...props}
              hidden={!!active}
              onOpen={(groupID, button) => {
                trigger.current = button;
                setActiveID(groupID);
              }}
            />

            {active && (
              <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-card">
                <div className="flex min-h-[60px] items-center gap-2.5 border-b border-border/60 px-4 py-3 sm:px-6">
                  <button
                    ref={back}
                    type="button"
                    aria-label={`返回${label}列表`}
                    className="flex size-8 shrink-0 items-center justify-center rounded-full border border-border/70 bg-background text-muted-foreground transition-[color,background-color,transform] duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-95 motion-reduce:transform-none"
                    onClick={() => setActiveID(undefined)}
                  >
                    <ArrowLeft className="size-4" />
                  </button>
                  <div className="min-w-0 flex-1">
                    <h3 className="break-words text-[15px] font-semibold leading-snug text-foreground">
                      {active.name}
                    </h3>
                    <GroupInfo group={active} isMovie={isMovie} />
                  </div>
                  {!isMovie && (
                    <ReleaseGroupAction
                      group={active}
                      parsing={props.parsingGroupID === active.groupID}
                      onSubscribe={props.onAddGroup}
                      onViewSubscription={props.onViewSubscription}
                    />
                  )}
                </div>

                {orderedGroups.length > 1 && (
                  <div
                    role="tablist"
                    aria-label={`快速切换${label}`}
                    className="scrollbar-hide flex shrink-0 items-center gap-1.5 overflow-x-auto border-b border-border/60 bg-muted/35 px-4 py-2 sm:px-6"
                  >
                    {orderedGroups.map((group) => {
                      const selected = group.groupID === active.groupID;
                      return (
                        <button
                          key={group.groupID}
                          type="button"
                          role="tab"
                          aria-selected={selected}
                          onClick={() => setActiveID(group.groupID)}
                          className={cn(
                            "inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium transition-[color,background-color,border-color,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-[0.97] motion-reduce:transform-none",
                            selected
                              ? "border-transparent bg-gradient-to-r from-primary to-blue-500 text-white shadow-sm shadow-primary/20"
                              : "border-border/75 bg-card text-muted-foreground hover:border-border hover:text-foreground"
                          )}
                        >
                          {group.subscribed && (
                            <span
                              aria-hidden
                              className={cn(
                                "size-1.5 rounded-full",
                                selected ? "bg-white" : "bg-emerald-500"
                              )}
                            />
                          )}
                          <span className="max-w-[140px] truncate">
                            {group.name}
                          </span>
                          {!isMovie && !!group.latestEpisode && (
                            <span
                              className={cn(
                                "text-[10.5px] tabular-nums",
                                selected ? "text-white/90" : "opacity-65"
                              )}
                            >
                              E{group.latestEpisode}
                            </span>
                          )}
                        </button>
                      );
                    })}
                  </div>
                )}

                <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-[max(1.25rem,env(safe-area-inset-bottom))] pt-4 sm:px-6">
                  <GroupResources
                    source={source}
                    bangumiID={item.bangumiID}
                    group={active}
                    isMovie={isMovie}
                    onAddResource={props.onAddResource}
                  />
                </div>
              </section>
            )}
          </Dialog.Content>
        </Dialog.Overlay>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

type GroupDirectoryProps = Omit<
  BangumiInspectorProps,
  "onClose" | "onAddResource" | "showOverview"
> & {
  hidden: boolean;
  onOpen: (id: string, button: HTMLButtonElement) => void;
};

function GroupDirectory(props: GroupDirectoryProps) {
  const { item, detail, error, source } = props;
  const [filter, setFilter] = useState("");
  const list = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const groups = detail?.releaseGroups ?? [];
  const subscribedCount = groups.filter((group) => group.subscribed).length;
  const previousCount = useRef(subscribedCount);
  // Saving a subscription moves its row to the top. A plain round trip to
  // the resource list must leave the directory's scroll position alone.
  useLayoutEffect(() => {
    if (props.hidden) return;
    if (subscribedCount > previousCount.current && list.current) {
      list.current.scrollTop = 0;
    }
    previousCount.current = subscribedCount;
  }, [props.hidden, subscribedCount]);

  const term = filter.trim().toLowerCase();
  const visible = orderReleaseGroups(
    groups.filter((group) => group.name.toLowerCase().includes(term))
  );
  const isMovie = isMovieBangumi(item);
  const label = isMovie ? "资源组" : "字幕组";
  const alternative = (
    <SourceAlternative
      key={!detail && !error ? "waiting" : "ready"}
      source={source}
      waiting={!detail && !error}
      searchByName
      onSwitch={props.onSearchElsewhere}
    />
  );

  function renderList() {
    if (!detail && error) {
      return (
        <>
          <DiscoveryErrorState
            title={`${label}加载失败`}
            description={extractErrorMessage(error)}
            onRetry={props.onRetry}
          />
          {alternative}
        </>
      );
    }
    if (!detail) {
      return (
        <>
          {alternative}
          <GroupListSkeleton label={label} />
        </>
      );
    }
    if (!visible.length) {
      const Icon = term ? Search : Captions;
      const empty = isMovie ? "暂无可用资源" : "暂无可订阅字幕组";
      return (
        <div className="flex flex-col items-center gap-3 py-16 text-center text-sm text-muted-foreground md:py-24">
          <div className="flex size-11 items-center justify-center rounded-2xl bg-muted/80 text-muted-foreground/70">
            <Icon aria-hidden className="size-5" />
          </div>
          <p role="status">{term ? `没有匹配的${label}` : empty}</p>
          {term ? (
            <button
              type="button"
              className="rounded-lg px-3 py-1.5 text-xs font-semibold text-sky-700 transition-colors hover:bg-muted dark:text-sky-300"
              onClick={() => {
                setFilter("");
                search.current?.focus();
              }}
            >
              清除筛选
            </button>
          ) : (
            alternative
          )}
        </div>
      );
    }
    return (
      <ul className="space-y-2 py-3">
        {visible.map((group) => (
          <ReleaseGroupRow
            key={group.groupID}
            group={group}
            isMovie={isMovie}
            parsing={props.parsingGroupID === group.groupID}
            onSubscribe={props.onAddGroup}
            onViewSubscription={props.onViewSubscription}
            onOpen={(button) => props.onOpen(group.groupID, button)}
          />
        ))}
      </ul>
    );
  }

  return (
    <section
      className={cn(
        "min-h-0 min-w-0 flex-1 flex-col bg-card",
        props.hidden ? "hidden" : "flex"
      )}
    >
      <div className="flex min-h-[56px] items-center justify-between gap-3 border-b border-border/60 px-4 py-2.5 sm:px-6">
        <div className="flex shrink-0 items-center gap-2">
          <h3 className="text-[15px] font-semibold tracking-tight text-foreground">
            {isMovie ? "选择资源组" : "选择字幕组"}
          </h3>
          {detail && (
            <span
              className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[11px] font-semibold tabular-nums text-muted-foreground"
              aria-live="polite"
            >
              {term ? `${visible.length}/` : ""}
              {groups.length}
            </span>
          )}
        </div>
        {(groups.length > 6 || filter) && (
          <div className="relative min-w-0 max-w-[168px] sm:max-w-[196px]">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 z-10 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              ref={search}
              type="search"
              value={filter}
              onChange={(event) => {
                setFilter(event.target.value);
                if (list.current) list.current.scrollTop = 0;
              }}
              aria-label={`筛选${label}`}
              placeholder="搜索组名"
              className="h-8 rounded-xl border-border/60 bg-muted/55 pl-8 pr-2.5 text-base shadow-none placeholder:text-xs focus-visible:border-primary/50 focus-visible:bg-background focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-primary focus-visible:ring-offset-0 md:text-xs"
            />
          </div>
        )}
      </div>
      <div
        ref={list}
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-[max(1rem,env(safe-area-inset-bottom))] [overflow-anchor:none] sm:px-6"
      >
        {detail && error && (
          <p
            role="status"
            className="mt-3 rounded-xl border border-destructive/20 bg-destructive/5 px-3 py-2 text-xs text-destructive"
          >
            刷新失败，仍显示上一次结果。{extractErrorMessage(error)}
          </p>
        )}
        {renderList()}
      </div>
    </section>
  );
}

function GroupListSkeleton({ label }: { label: string }) {
  return (
    <div role="status" className="space-y-2 py-3">
      <span className="sr-only">正在加载{label}</span>
      {[0, 1, 2, 3, 4, 5].map((n) => (
        <div
          key={n}
          className="flex h-[60px] items-center justify-between rounded-xl border border-border/50 bg-background/60 px-3.5"
        >
          <div className="space-y-2">
            <Skeleton className="h-3.5 w-32 motion-reduce:animate-none" />
            <Skeleton className="h-2.5 w-24 motion-reduce:animate-none" />
          </div>
          <Skeleton className="h-7 w-14 rounded-lg motion-reduce:animate-none" />
        </div>
      ))}
    </div>
  );
}
