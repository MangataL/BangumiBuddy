import { useState, useEffect, useMemo, useRef, useCallback } from "react";
import { ChevronDown } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Pagination,
  PaginationContent,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
} from "@/components/ui/pagination";
import { Badge } from "@/components/ui/badge";
import { TooltipProvider } from "@/components/ui/tooltip";
import {
  HybridTooltip,
  HybridTooltipContent,
  HybridTooltipTrigger,
} from "@/components/common/tooltip";
import { Skeleton } from "@/components/ui/skeleton";
import { useToast } from "@/hooks/useToast";
import subscriptionAPI, {
  ListRecentUpdatedTorrentsReq,
  RecentUpdatedTorrent,
} from "@/api/subscription";
import { toZonedTime, format } from "date-fns-tz";
import { cn } from "@/lib/utils";
import { formatDate } from "@/utils/time";
import { extractErrorMessage } from "@/utils/error";
import { renderDownloadStatus } from "@/utils/status";
import { EpisodePreviewBadge } from "./torrent-file-preview";

interface RecentUpdatesDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

type TimeRange = {
  label: string;
  startTime: Date;
  endTime: Date;
};

const getDayTime = (date: Date) => {
  const start = new Date(date.setHours(0, 0, 0, 0));
  const end = new Date(date);
  end.setHours(23, 59, 59, 999);
  return { start, end };
};

const getTimeRanges = (day: number): Record<string, TimeRange> => {
  const now = new Date(day);
  const { start: todayStart, end: todayEnd } = getDayTime(now);

  const weekAgo = new Date(now);
  weekAgo.setDate(weekAgo.getDate() - 6);
  const { start: weekAgoStart } = getDayTime(weekAgo);

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  const { start: yesterdayStart, end: yesterdayEnd } = getDayTime(yesterday);

  const pastThreeDays = new Date(now);
  pastThreeDays.setDate(pastThreeDays.getDate() - 2);
  const { start: pastThreeDaysStart } = getDayTime(pastThreeDays);
  return {
    "yesterday-to-now": {
      label: "昨天至今",
      startTime: yesterdayStart,
      endTime: todayEnd,
    },
    today: {
      label: "今天",
      startTime: todayStart,
      endTime: todayEnd,
    },
    yesterday: {
      label: "昨天",
      startTime: yesterdayStart,
      endTime: yesterdayEnd,
    },
    "three-days": {
      label: "近三天",
      startTime: pastThreeDaysStart,
      endTime: todayEnd,
    },
    week: {
      label: "最近一周",
      startTime: weekAgoStart,
      endTime: todayEnd,
    },
  };
};

export function RecentUpdatesDialog({
  open,
  onOpenChange,
}: RecentUpdatesDialogProps) {
  const { toast } = useToast();
  const [activeTab, setActiveTab] = useState("yesterday-to-now");
  const [torrents, setTorrents] = useState<RecentUpdatedTorrent[]>([]);
  const [total, setTotal] = useState(0);
  const [currentPage, setCurrentPage] = useState(1);
  const [loading, setLoading] = useState(false);
  const [showLoadingUI, setShowLoadingUI] = useState(false);
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const pageSize = 5;
  const currentRequest = useRef<AbortController | null>(null);
  const cacheRef = useRef<
    Record<string, { torrents: RecentUpdatedTorrent[]; total: number }>
  >({});

  const today = new Date().setHours(0, 0, 0, 0);
  const timeRanges = useMemo(() => getTimeRanges(today), [today]);
  const totalPages = useMemo(
    () => Math.ceil(total / pageSize),
    [total, pageSize]
  );

  // 避免“闪一下骨架屏”：只有加载超过一定时间才显示加载 UI
  useEffect(() => {
    if (!loading) {
      setShowLoadingUI(false);
      return;
    }
    const t = window.setTimeout(() => setShowLoadingUI(true), 150);
    return () => window.clearTimeout(t);
  }, [loading]);

  const fetchTorrents = useCallback(async (page: number) => {
    const selectedRange = timeRanges[activeTab];
    if (!selectedRange) return;
    currentRequest.current?.abort();
    const request = new AbortController();
    currentRequest.current = request;
    const { signal } = request;
    try {
      setLoading(true);
      setExpandedKey(null);
      const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
      const toRFC3339 = (date: Date) =>
        format(toZonedTime(date, timeZone), "yyyy-MM-dd'T'HH:mm:ssXXX", { timeZone });
      const params: ListRecentUpdatedTorrentsReq = {
        start_time: toRFC3339(selectedRange.startTime),
        end_time: toRFC3339(selectedRange.endTime),
        page,
        page_size: pageSize,
      };
      const data = await subscriptionAPI.listRecentUpdatedTorrents(params, signal);
      if (signal.aborted) return;
      setTorrents(data.torrents);
      setTotal(data.total);
      setCurrentPage(page);
      // 只在重开弹窗或切换日期时复用第一页。
      if (page === 1) cacheRef.current[activeTab] = data;
    } catch (error) {
      if (!signal.aborted) {
        toast({
          title: "获取近期更新失败",
          description: extractErrorMessage(error),
          variant: "destructive",
        });
      }
    } finally {
      if (!signal.aborted) setLoading(false);
    }
  }, [activeTab, timeRanges, toast]);

  useEffect(() => {
    cacheRef.current = {};
  }, [today]);

  useEffect(() => {
    if (!open) return;
    setCurrentPage(1);
    const cached = cacheRef.current[activeTab];
    setTorrents(cached?.torrents ?? []);
    setTotal(cached?.total ?? 0);
    void fetchTorrents(1);
    return () => currentRequest.current?.abort();
  }, [open, activeTab, fetchTorrents]);

  const toggleExpand = (key: string) => {
    setExpandedKey((prev) => (prev === key ? null : key));
  };

  const renderPagination = () => {
    if (totalPages <= 1) return null;

    return (
      <Pagination>
        <PaginationContent>
          <PaginationItem>
            <PaginationPrevious
              onClick={() => currentPage > 1 && fetchTorrents(currentPage - 1)}
              className={
                currentPage <= 1 || loading
                  ? "pointer-events-none opacity-50"
                  : ""
              }
            />
          </PaginationItem>

          {Array.from({ length: Math.min(5, totalPages) }, (_, i) => {
            let pageNum = i + 1;
            if (currentPage > 3 && totalPages > 5) {
              if (currentPage + 2 > totalPages) {
                pageNum = totalPages - 4 + i;
              } else {
                pageNum = currentPage - 2 + i;
              }
            }

            return (
              <PaginationItem key={pageNum}>
                <PaginationLink
                  isActive={pageNum === currentPage}
                  onClick={() => !loading && fetchTorrents(pageNum)}
                  className={loading ? "pointer-events-none opacity-50" : ""}
                >
                  {pageNum}
                </PaginationLink>
              </PaginationItem>
            );
          })}

          <PaginationItem>
            <PaginationNext
              onClick={() =>
                currentPage < totalPages && fetchTorrents(currentPage + 1)
              }
              className={
                currentPage >= totalPages || loading
                  ? "pointer-events-none opacity-50"
                  : ""
              }
            />
          </PaginationItem>
        </PaginationContent>
      </Pagination>
    );
  };

  const renderStatusBadge = (torrent: RecentUpdatedTorrent) => {
    const { color, text } = renderDownloadStatus(torrent.status);
    const badge = (
      <Badge className={`${color} text-white whitespace-nowrap`}>{text}</Badge>
    );

    if (!torrent.statusDetail) {
      return badge;
    }

    return (
      <TooltipProvider>
        <HybridTooltip>
          <HybridTooltipTrigger asChild>
            <div className="inline-block whitespace-nowrap">{badge}</div>
          </HybridTooltipTrigger>
          <HybridTooltipContent
            side="bottom"
            className="max-w-[250px] break-words whitespace-normal"
          >
            <p className="text-xs sm:text-sm">{torrent.statusDetail}</p>
          </HybridTooltipContent>
        </HybridTooltip>
      </TooltipProvider>
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl w-[95dvw] sm:w-[90dvw] max-h-[90dvh] overflow-hidden rounded-xl border-primary/20 bg-card/95 backdrop-blur-md scrollbar-hide flex flex-col">
        <DialogHeader>
          <DialogTitle className="text-xl sm:text-2xl font-bold">
            近期更新
          </DialogTitle>
        </DialogHeader>
        <DialogDescription></DialogDescription>

        <div className="overflow-hidden flex flex-col">
          <Tabs
            defaultValue="yesterday-to-now"
            value={activeTab}
            onValueChange={setActiveTab}
            className="w-full flex flex-col"
          >
            <TabsList className="w-full justify-center sm:justify-start mb-4 overflow-x-auto">
              {Object.entries(timeRanges).map(([key, range]) => (
                <TabsTrigger
                  key={key}
                  value={key}
                  className="min-w-fit text-sm px-2 py-1 sm:px-3"
                >
                  {range.label}
                </TabsTrigger>
              ))}
            </TabsList>

            {Object.keys(timeRanges).map((key) => (
              <TabsContent
                key={key}
                value={key}
                className="transition-opacity duration-200"
              >
                <div className="flex flex-col">
                  <div className="rounded-xl border overflow-y-auto h-[420px] sm:h-[460px]">
                    {showLoadingUI && loading && torrents.length === 0 ? (
                      <div className="divide-y">
                        {Array(pageSize)
                          .fill(0)
                          .map((_, index) => (
                            <div
                              key={index}
                              className="flex items-start gap-3 p-3 sm:p-4"
                            >
                              <Skeleton className="h-16 w-11 shrink-0 rounded-md sm:h-[72px] sm:w-12" />
                              <div className="flex-1 space-y-2">
                                <Skeleton className="h-4 w-36 sm:h-5 sm:w-48" />
                                <div className="flex gap-2">
                                  <Skeleton className="h-5 w-16 rounded-full" />
                                  <Skeleton className="h-5 w-24 rounded-md" />
                                </div>
                                <Skeleton className="h-3 w-28 sm:hidden" />
                              </div>
                              <Skeleton className="h-6 w-16 shrink-0 rounded-full" />
                            </div>
                          ))}
                      </div>
                    ) : torrents.length === 0 ? (
                      <div className="h-full flex items-center justify-center py-8 sm:py-12 text-center px-4">
                        <div className="flex flex-col items-center justify-center">
                          <img
                            src="/favicon.ico?v=1"
                            alt="暂无更新"
                            onError={(e) => {
                              const target = e.target as HTMLImageElement;
                              target.onerror = null;
                              target.style.display = "none";
                            }}
                            className="w-32 sm:h-32 mb-4"
                          />
                          <div className="text-lg sm:text-xl font-bold text-primary mt-2 sm:mt-4">
                            现在还没有更新哦
                          </div>
                          <div className="text-sm sm:text-base text-secondary-foreground mt-1 sm:mt-2">
                            稍后再来看看吧~
                          </div>
                        </div>
                      </div>
                    ) : (
                      <div className="divide-y">
                        {torrents.map((torrent, index) => {
                          const rowKey = torrent.hash || `${index}`;
                          const hasDetails = Boolean(
                            torrent.rssItem ||
                              torrent.torrentName ||
                              torrent.statusDetail
                          );
                          const isExpanded = expandedKey === rowKey;

                          return (
                            <div
                              key={rowKey}
                              onClick={() => hasDetails && toggleExpand(rowKey)}
                              className={cn(
                                "p-3 sm:p-3.5 transition-colors",
                                hasDetails && "cursor-pointer hover:bg-muted/30",
                                isExpanded && "bg-muted/20"
                              )}
                            >
                              <div className="flex items-start gap-3">
                                <img
                                  src={
                                    torrent.posterURL ||
                                    "/placeholder.svg?height=80&width=60"
                                  }
                                  alt={torrent.bangumiName}
                                  className="h-16 w-11 shrink-0 rounded-md object-cover bg-muted/40 sm:h-[72px] sm:w-12"
                                />
                                <div className="min-w-0 flex-1">
                                  <div className="flex items-start justify-between gap-2">
                                    <div className="min-w-0 flex-1">
                                      <div className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5">
                                        <span className="font-medium text-sm sm:text-base text-primary leading-snug">
                                          {torrent.bangumiName}
                                        </span>
                                        <span className="whitespace-nowrap text-xs sm:text-sm text-muted-foreground">
                                          第{torrent.season}季
                                        </span>
                                      </div>
                                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                                        <span
                                          onClick={(e) => e.stopPropagation()}
                                        >
                                          <EpisodePreviewBadge
                                            preview={torrent}
                                            collection={torrent.collection}
                                          />
                                        </span>
                                        {torrent.releaseGroup && (
                                          <span className="max-w-full truncate rounded-md bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">
                                            {torrent.releaseGroup}
                                          </span>
                                        )}
                                      </div>
                                    </div>
                                    <div className="flex shrink-0 items-center gap-2 sm:gap-3">
                                      <span className="hidden whitespace-nowrap text-xs text-muted-foreground tabular-nums sm:inline">
                                        {formatDate(torrent.createdAt)}
                                      </span>
                                      <div
                                        onClick={(e) => e.stopPropagation()}
                                      >
                                        {renderStatusBadge(torrent)}
                                      </div>
                                      {hasDetails && (
                                        <button
                                          type="button"
                                          aria-expanded={isExpanded}
                                          aria-label={
                                            isExpanded
                                              ? "收起种子详情"
                                              : "展开种子详情"
                                          }
                                          onClick={(e) => {
                                            e.stopPropagation();
                                            toggleExpand(rowKey);
                                          }}
                                          className="hidden h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground sm:inline-flex"
                                        >
                                          <ChevronDown
                                            className={cn(
                                              "h-4 w-4 transition-transform duration-200",
                                              isExpanded && "rotate-180"
                                            )}
                                          />
                                        </button>
                                      )}
                                    </div>
                                  </div>

                                  <div className="mt-2 flex items-center justify-between text-xs text-muted-foreground sm:hidden">
                                    <span className="tabular-nums">
                                      {formatDate(torrent.createdAt)}
                                    </span>
                                    {hasDetails && (
                                      <button
                                        type="button"
                                        aria-expanded={isExpanded}
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          toggleExpand(rowKey);
                                        }}
                                        className="inline-flex items-center gap-0.5 text-muted-foreground"
                                      >
                                        <span>
                                          {isExpanded ? "收起种子" : "查看种子"}
                                        </span>
                                        <ChevronDown
                                          className={cn(
                                            "h-3.5 w-3.5 transition-transform duration-200",
                                            isExpanded && "rotate-180"
                                          )}
                                        />
                                      </button>
                                    )}
                                  </div>
                                </div>
                              </div>

                              {isExpanded && hasDetails && (
                                <div
                                  onClick={(e) => e.stopPropagation()}
                                  className="mt-2.5 space-y-2 rounded-lg border border-border/60 bg-muted/40 p-2.5 text-xs"
                                >
                                  {torrent.rssItem && (
                                    <div className="space-y-0.5">
                                      <div className="font-medium text-muted-foreground">
                                        RSS 订阅项
                                      </div>
                                      <div className="break-all leading-relaxed text-foreground/90">
                                        {torrent.rssItem}
                                      </div>
                                    </div>
                                  )}
                                  {torrent.torrentName && (
                                    <div className="space-y-0.5">
                                      <div className="font-medium text-muted-foreground">
                                        种子名
                                      </div>
                                      <div className="break-all font-mono leading-relaxed text-foreground/80">
                                        {torrent.torrentName}
                                      </div>
                                    </div>
                                  )}
                                  {torrent.statusDetail && (
                                    <div className="space-y-0.5">
                                      <div className="font-medium text-destructive">
                                        状态详情
                                      </div>
                                      <div className="break-words leading-relaxed text-destructive/90">
                                        {torrent.statusDetail}
                                      </div>
                                    </div>
                                  )}
                                </div>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </div>

                  {/* 固定占位高度，避免“有/无分页”导致 Dialog 高度抖动 */}
                  <div className="mt-4 h-12 flex items-center justify-center">
                    {renderPagination()}
                  </div>
                </div>
              </TabsContent>
            ))}
          </Tabs>
        </div>
      </DialogContent>
    </Dialog>
  );
}
