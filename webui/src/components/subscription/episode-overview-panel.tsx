import { useMemo, useState } from "react";
import {
  CheckCircle2,
  CircleAlert,
  CircleArrowRight,
  Loader2,
  Trash2,
  X,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import { torrentCanTransfer } from "@/utils/util";
import type {
  BangumiEpisode,
  BangumiEpisodesResp,
  EpisodeFile,
  ReleaseGroupSubscription,
} from "@/api/subscription";

const EMPTY_EPISODES: BangumiEpisode[] = [];

interface EpisodeOverviewPanelProps {
  data: BangumiEpisodesResp | null;
  loading: boolean;
  releaseGroups: ReleaseGroupSubscription[];
  onDeleteGroup: (group: ReleaseGroupSubscription, label?: string) => void;
  onDeleteFile: (
    name: string,
    hash: string,
    deleteSourceFile: boolean,
    isCollection: boolean,
    subscriptionID: string
  ) => void;
  onTransferFile: (hash: string, subscriptionID: string) => void;
}

interface ReleaseGroupColumn {
  key: string;
  releaseGroup: string;
  subscriptions: ReleaseGroupSubscription[];
  subscriptionIDs: Set<string>;
  allInactive: boolean;
  priorityLabel: string;
}

function getIndicatorMeta(ep: BangumiEpisode, file: EpisodeFile) {
  if (file.effectiveStatus === "active") {
    return {
      kind: "active" as const,
      ariaLabel: "生效",
    };
  }
  if (file.effectiveStatus === "error") {
    return {
      kind: "error" as const,
      ariaLabel: "异常",
    };
  }
  if (file.effectiveStatus === "downloading") {
    return {
      kind: "downloading" as const,
      ariaLabel: "下载中",
    };
  }
  if (ep.duplicated) {
    return {
      kind: "duplicate" as const,
      ariaLabel: "重复",
    };
  }
  if (file.effectiveStatus === "downloaded") {
    return {
      kind: "downloading" as const,
      ariaLabel: "已下载",
    };
  }
  return {
    kind: "untransferred" as const,
    ariaLabel: "未入库",
  };
}

function formatEpisodeNum(ep: number) {
  return `E${ep.toString().padStart(2, "0")}`;
}

function formatSubscriptionScope(
  sub: ReleaseGroupSubscription,
  episodesBySubID: Map<string, number[]>
): string {
  const eps = episodesBySubID.get(sub.subscriptionID);
  if (eps && eps.length > 0) {
    const minEp = eps[0];
    const maxEp = eps[eps.length - 1];
    return minEp === maxEp
      ? formatEpisodeNum(minEp)
      : `${formatEpisodeNum(minEp)}-${formatEpisodeNum(maxEp)}`;
  }
  if (sub.episodeOffset && sub.episodeOffset !== 0) {
    return `偏移 ${sub.episodeOffset > 0 ? `+${sub.episodeOffset}` : sub.episodeOffset}`;
  }
  return "暂无剧集";
}

export function EpisodeOverviewPanel({
  data,
  loading,
  releaseGroups,
  onDeleteGroup,
  onDeleteFile,
  onTransferFile,
}: EpisodeOverviewPanelProps) {
  const [onlyDuplicates, setOnlyDuplicates] = useState(false);

  const groups =
    data?.releaseGroups && data.releaseGroups.length > 0
      ? data.releaseGroups
      : releaseGroups;
  const allEpisodes = data?.episodes ?? EMPTY_EPISODES;
  const duplicateCount = data?.duplicateEpisodeCount ?? 0;
  const visibleEpisodes =
    onlyDuplicates && duplicateCount > 0
      ? allEpisodes.filter((ep) => ep.duplicated)
      : allEpisodes;

  const episodesBySubID = useMemo(() => {
    const map = new Map<string, number[]>();
    for (const ep of allEpisodes) {
      for (const file of ep.files) {
        let list = map.get(file.subscriptionID);
        if (!list) {
          list = [];
          map.set(file.subscriptionID, list);
        }
        if (list[list.length - 1] !== ep.episode) {
          list.push(ep.episode);
        }
      }
    }
    return map;
  }, [allEpisodes]);

  const columns = useMemo<ReleaseGroupColumn[]>(() => {
    const map = new Map<string, ReleaseGroupSubscription[]>();
    for (const sub of groups) {
      const key = sub.releaseGroup || sub.subscriptionID;
      const list = map.get(key) ?? [];
      list.push(sub);
      map.set(key, list);
    }

    return Array.from(map.entries()).map(([key, subs]) => {
      const sortedSubs = [...subs].sort((a, b) => {
        const aEps = episodesBySubID.get(a.subscriptionID);
        const bEps = episodesBySubID.get(b.subscriptionID);
        const aStart = aEps?.[0] ?? Number.MAX_SAFE_INTEGER;
        const bStart = bEps?.[0] ?? Number.MAX_SAFE_INTEGER;
        if (aStart !== bStart) return aStart - bStart;
        return (a.episodeOffset ?? 0) - (b.episodeOffset ?? 0);
      });
      const priorities = Array.from(new Set(sortedSubs.map((s) => s.priority))).sort(
        (a, b) => a - b
      );
      const priorityLabel = `优先级:${priorities.join("、")}`;
      return {
        key,
        releaseGroup: sortedSubs[0].releaseGroup,
        subscriptions: sortedSubs,
        subscriptionIDs: new Set(sortedSubs.map((s) => s.subscriptionID)),
        allInactive: sortedSubs.every((s) => !s.active),
        priorityLabel,
      };
    });
  }, [groups, episodesBySubID]);

  return (
    <div className="space-y-3 min-h-[420px] animate-in fade-in duration-200">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <div className="flex flex-wrap items-center gap-3">
          <span className="inline-flex items-center gap-1.5">
            <CheckCircle2 className="h-3.5 w-3.5 text-green-500" />
            生效
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-full bg-amber-500 ring-2 ring-amber-500/20" />
            重复
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-full bg-blue-500" />
            下载中
          </span>
          <span className="inline-flex items-center gap-1.5">
            <CircleAlert className="h-3.5 w-3.5 text-destructive" />
            异常
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="text-muted-foreground/60">—</span>
            未下载
          </span>
        </div>

        {duplicateCount > 0 && (
          <div className="inline-flex items-center rounded-lg border bg-muted/30 p-0.5">
            <button
              type="button"
              onClick={() => setOnlyDuplicates(false)}
              className={cn(
                "rounded-md px-2.5 py-1 text-xs transition-colors",
                !onlyDuplicates
                  ? "bg-background text-foreground font-medium shadow-sm"
                  : "text-muted-foreground hover:text-foreground"
              )}
            >
              全部 ({allEpisodes.length})
            </button>
            <button
              type="button"
              onClick={() => setOnlyDuplicates(true)}
              className={cn(
                "rounded-md px-2.5 py-1 text-xs transition-colors",
                onlyDuplicates
                  ? "bg-background text-amber-600 dark:text-amber-400 font-medium shadow-sm"
                  : "text-muted-foreground hover:text-foreground"
              )}
            >
              仅看重复 ({duplicateCount})
            </button>
          </div>
        )}
      </div>

      {loading && !data ? (
        <div className="flex justify-center items-center h-[360px] text-muted-foreground gap-2">
          <Loader2 className="h-4 w-4 animate-spin" />
          加载中...
        </div>
      ) : visibleEpisodes.length === 0 ? (
        <div className="flex justify-center items-center h-[360px] text-sm text-muted-foreground">
          暂无本地剧集记录
        </div>
      ) : (
        <div className="rounded-xl border overflow-auto max-h-[52dvh] md:max-h-[460px]">
          <table className="w-full border-collapse text-sm">
            <thead className="sticky top-0 z-20 bg-muted/90 backdrop-blur-sm">
              <tr className="border-b">
                <th className="sticky left-0 z-30 bg-muted/90 backdrop-blur-sm px-4 py-2.5 text-left text-xs font-medium text-muted-foreground w-[96px] min-w-[96px]">
                  集数
                </th>
                {columns.map((col) => (
                  <th
                    key={col.key}
                    className="border-l px-3 py-2 text-center font-normal min-w-[160px]"
                  >
                    <div className="inline-flex items-center justify-center gap-1.5 max-w-full">
                      <span className="text-xs font-medium text-foreground truncate">
                        {col.releaseGroup}
                      </span>
                      <span className="text-[11px] text-muted-foreground shrink-0">
                        {col.priorityLabel}
                      </span>
                      {col.subscriptions.length > 1 && (
                        <Badge
                          variant="outline"
                          className="px-1 py-0 text-[10px] text-muted-foreground shrink-0 font-normal"
                        >
                          {col.subscriptions.length}个订阅
                        </Badge>
                      )}
                      {col.allInactive && (
                        <Badge
                          variant="outline"
                          className="px-1 py-0 text-[10px] text-muted-foreground shrink-0"
                        >
                          已禁用
                        </Badge>
                      )}
                      {col.subscriptions.length === 1 ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          aria-label={`删除 ${col.releaseGroup} 订阅`}
                          className="h-6 w-6 rounded-full text-muted-foreground hover:text-destructive hover:bg-destructive/10 shrink-0"
                          onClick={() => onDeleteGroup(col.subscriptions[0])}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      ) : (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon"
                              aria-label={`删除 ${col.releaseGroup} 订阅`}
                              className="h-6 w-6 rounded-full text-muted-foreground hover:text-destructive hover:bg-destructive/10 shrink-0"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent
                            align="end"
                            className="w-56 rounded-xl"
                          >
                            {col.subscriptions.map((sub) => {
                              const scope = formatSubscriptionScope(
                                sub,
                                episodesBySubID
                              );
                              const label = `${sub.releaseGroup} (${scope})`;
                              return (
                                <DropdownMenuItem
                                  key={sub.subscriptionID}
                                  className="text-destructive focus:text-destructive"
                                  onClick={() => onDeleteGroup(sub, label)}
                                >
                                  删除 {scope} · 优先级:{sub.priority}
                                  {!sub.active ? " (已禁用)" : ""}
                                </DropdownMenuItem>
                              );
                            })}
                          </DropdownMenuContent>
                        </DropdownMenu>
                      )}
                    </div>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {visibleEpisodes.map((ep) => {
                const episodeLabel = `S${ep.season
                  .toString()
                  .padStart(2, "0")}E${ep.episode.toString().padStart(2, "0")}`;

                return (
                  <tr
                    key={`${ep.season}-${ep.episode}`}
                    className="border-b last:border-b-0 hover:bg-muted/20 transition-colors"
                  >
                    <td className="sticky left-0 z-10 bg-background/95 backdrop-blur-sm px-4 py-2.5 font-mono text-xs text-muted-foreground whitespace-nowrap">
                      {episodeLabel}
                    </td>

                    {columns.map((col) => {
                      const cellFiles = ep.files.filter((f) =>
                        col.subscriptionIDs.has(f.subscriptionID)
                      );

                      return (
                        <td
                          key={col.key}
                          className="border-l px-3 py-2 text-center align-middle"
                        >
                          {cellFiles.length === 0 ? (
                            <span
                              className="text-muted-foreground/40 select-none text-xs"
                              aria-label="未下载"
                            >
                              —
                            </span>
                          ) : (
                            <div className="flex flex-col items-center gap-1.5">
                              {cellFiles.map((file, idx) => {
                                const displayName =
                                  file.fileName || file.torrentName;
                                const indicator = getIndicatorMeta(ep, file);

                                return (
                                  <div
                                    key={`${file.torrentHash}-${file.fileName}-${idx}`}
                                    className="inline-flex items-center justify-center gap-1.5"
                                  >
                                    <span
                                      aria-label={`${col.releaseGroup} ${episodeLabel} ${indicator.ariaLabel}`}
                                      className="inline-flex items-center justify-center h-6 w-6"
                                    >
                                      {indicator.kind === "active" ? (
                                        <CheckCircle2 className="h-4 w-4 text-green-500" />
                                      ) : indicator.kind === "duplicate" ? (
                                        <span className="h-2.5 w-2.5 rounded-full bg-amber-500 ring-4 ring-amber-500/20" />
                                      ) : indicator.kind === "downloading" ? (
                                        <span className="h-2.5 w-2.5 rounded-full bg-blue-500 animate-pulse" />
                                      ) : indicator.kind === "error" ? (
                                        <CircleAlert className="h-4 w-4 text-destructive" />
                                      ) : (
                                        <span className="h-2.5 w-2.5 rounded-full bg-muted-foreground/50" />
                                      )}
                                    </span>

                                    {file.collection && (
                                      <Badge
                                        variant="outline"
                                        className="px-1.5 py-0 text-[10px] leading-4 bg-muted/60 text-muted-foreground border-border font-normal"
                                      >
                                        合集
                                      </Badge>
                                    )}

                                    {torrentCanTransfer(file.torrentStatus) &&
                                      file.effectiveStatus !== "active" && (
                                        <Button
                                          type="button"
                                          size="icon"
                                          variant="ghost"
                                          aria-label={`转移 ${displayName}`}
                                          className="h-6 w-6 rounded-full text-muted-foreground hover:text-foreground"
                                          onClick={() =>
                                            onTransferFile(file.torrentHash, file.subscriptionID)
                                          }
                                        >
                                          <CircleArrowRight className="h-3.5 w-3.5" />
                                        </Button>
                                      )}

                                    <DropdownMenu>
                                      <DropdownMenuTrigger asChild>
                                        <Button
                                          type="button"
                                          size="icon"
                                          variant="ghost"
                                          aria-label={`删除 ${displayName}`}
                                          className="h-6 w-6 rounded-full text-muted-foreground hover:text-destructive"
                                        >
                                          <X className="h-3.5 w-3.5" />
                                        </Button>
                                      </DropdownMenuTrigger>
                                      <DropdownMenuContent
                                        align="end"
                                        className="w-48 rounded-xl"
                                      >
                                        <DropdownMenuItem
                                          onClick={() =>
                                            onDeleteFile(
                                              displayName,
                                              file.torrentHash,
                                              false,
                                              file.collection,
                                              file.subscriptionID
                                            )
                                          }
                                        >
                                          删除媒体库文件
                                        </DropdownMenuItem>
                                        <DropdownMenuItem
                                          onClick={() =>
                                            onDeleteFile(
                                              displayName,
                                              file.torrentHash,
                                              true,
                                              file.collection,
                                              file.subscriptionID
                                            )
                                          }
                                        >
                                          删除源文件与媒体库文件
                                        </DropdownMenuItem>
                                      </DropdownMenuContent>
                                    </DropdownMenu>
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </td>
                      );
                    })}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
