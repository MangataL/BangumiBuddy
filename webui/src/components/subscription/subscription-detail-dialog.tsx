import type React from "react";
import { useState, useEffect, useLayoutEffect, useRef, useCallback } from "react";
import {
  X,
  SettingsIcon,
  Eye,
  FileBox,
  Star,
  Save,
  CircleSlash,
  CheckSquare,
  Info,
  Play,
  Trash2,
  Loader2,
  CheckCircle2,
  PauseCircle,
  CircleArrowDown,
  CircleAlert,
  CircleX,
  CircleArrowRight,
  LayoutGrid,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Progress } from "@/components/ui/progress";
import { useToast } from "@/hooks/useToast";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import subscriptionAPI, {
  type Bangumi,
  type BangumiBase,
  type BangumiEpisodesResp,
  type RSSMatch,
  ReleaseGroupSubscription,
  type Torrent,
  TorrentStatusSet,
} from "@/api/subscription";
import { EpisodeOverviewPanel } from "./episode-overview-panel";
import { MatchInput } from "../common/match-input";
import { EpisodePositionInput } from "./episode-position-input";
import { extractErrorMessage } from "@/utils/error";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import {
  HybridTooltip,
  HybridTooltipContent,
  HybridTooltipTrigger,
} from "@/components/common/tooltip";
import { Checkbox } from "@/components/ui/checkbox";
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from "@/components/ui/hover-card";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { EpisodePreviewBadge, TorrentFileDetailsDialog } from "./torrent-file-preview";
import { formatDate } from "@/utils/time";
import { useVisibleInterval } from "@/hooks/useVisibleInterval";
import { useMobile } from "@/hooks/useMobile";
import { torrentCanTransfer } from "@/utils/util";

const detailTabs = [
  { value: "config", label: "配置信息", icon: SettingsIcon },
  { value: "preview", label: "订阅预览", icon: Eye },
  { value: "files", label: "文件管理", icon: FileBox },
];

export interface SubscriptionInit {
  id: string;
  releaseGroups: ReleaseGroupSubscription[];
}

interface SubscriptionDetailDialogProps {
  bangumi: BangumiBase;
  selectedSubscriptionID: string;
  onClose: () => void;
}

interface DetailView {
  subscriptionID: string;
  signal: AbortSignal;
  tab: string | null;
  refreshFiles: () => Promise<void>;
  preview?: AbortController;
}

// 首次打开文件页前，剧集管理可能已经显示过尚未转移的文件。
function pendingInOverview(data: BangumiEpisodesResp) {
  const pending = new Map<string, Set<string>>();
  for (const episode of data.episodes ?? []) {
    for (const file of episode.files ?? []) {
      if (!file.torrentHash || file.torrentStatus === TorrentStatusSet.Transferred) continue;
      const hashes = pending.get(file.subscriptionID) ?? new Set<string>();
      hashes.add(file.torrentHash);
      pending.set(file.subscriptionID, hashes);
    }
  }
  return pending;
}

export function SubscriptionDetailDialog({
  bangumi,
  selectedSubscriptionID,
  onClose,
}: SubscriptionDetailDialogProps) {
  const { toast } = useToast();
  const [activeTab, setActiveTab] = useState("config");
  const [selectedSubGroup, setSelectedSubGroup] = useState<string | null>(
    () => bangumi.releaseGroups.find(
      (group) => group.subscriptionID === selectedSubscriptionID
    )?.releaseGroup ?? null
  );
  const [tabBusy, setTabBusy] = useState(false);
  const [detailLoading, setDetailLoading] = useState(true);
  const [detailAttempt, setDetailAttempt] = useState(0);
  const [deleting, setDeleting] = useState(false);
  const [writes, setWrites] = useState<{ id: string }[]>([]);
  // 切换视图会取消读取，但已提交的写入仍可能落库。同组的多个操作分别计入。
  const trackWrite = (id: string, operation: Promise<unknown>) => {
    const write = { id };
    setWrites(current => [...current, write]);
    return operation.finally(() => setWrites(current => current.filter(item => item !== write)));
  };
  const [isUpdating, setIsUpdating] = useState(false);
  const [bangumiDetails, setBangumiDetails] = useState<Bangumi | null>(null);
  const [loadedBackdrop, setLoadedBackdrop] = useState("");
  const [rssMatches, setRssMatches] = useState<RSSMatch[]>([]);
  const [subscriptionID, setSubscriptionID] = useState(selectedSubscriptionID);
  const [selectedItems, setSelectedItems] = useState<string[]>([]);
  const loading = tabBusy || (activeTab === "config" && detailLoading);
  const [viewMode, setViewMode] = useState<"group" | "overview">("group");
  const [episodesData, setEpisodesData] =
    useState<BangumiEpisodesResp | null>(null);
  const [episodesLoading, setEpisodesLoading] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<{
    subscriptionID: string;
    releaseGroup: string;
  } | null>(null);
  const [deleteFilesChecked, setDeleteFilesChecked] = useState(false);
  const waitingForWrite = writes.some(write => write.id === deleteTarget?.subscriptionID);
  const [collectionDeleteTarget, setCollectionDeleteTarget] = useState<{
    name: string;
    hash: string;
    deleteSourceFile: boolean;
    subscriptionID: string;
  } | null>(null);
  const [curReleaseGroups, setCurReleaseGroups] =
    useState(bangumi.releaseGroups);
  const hasMultipleGroups = useRef(curReleaseGroups.length > 1);
  const [fileList, setFileList] = useState<{ subscriptionID: string; rows: Torrent[] } | null>(null);
  const torrents = fileList?.subscriptionID === subscriptionID ? fileList.rows : [];
  const [detailHash, setDetailHash] = useState<string | null>(null);
  const [torrentLoadError, setTorrentLoadError] = useState<string | null>(null);
  const isMobile = useMobile();

  const overviewRequest = useRef<AbortController | null>(null);
  const overviewFailed = useRef(false);
  const overviewPending = useRef(new Map<string, Set<string>>());
  const pendingHashes = useRef(new Map<string, Set<string>>());
  const checkProgressOnFirstRead = useRef<string | null>(null);
  const currentView = useRef<DetailView | null>(null);
  const torrentRequestRef = useRef<AbortController | null>(null);
  const torrentLoadErrorRef = useRef<string | null>(null);

  // 状态图标的 Tooltip 组件
  const StatusTooltip = ({
    children,
    content,
    className = "w-8 h-8",
  }: {
    children: React.ReactNode;
    content: string;
    className?: string;
  }) => (
    <TooltipProvider>
      <HybridTooltip>
        <HybridTooltipTrigger>
          <div className={cn("flex items-center justify-center", className)}>
            {children}
          </div>
        </HybridTooltipTrigger>
        <HybridTooltipContent className="max-w-[200px] whitespace-normal break-words">
          {content}
        </HybridTooltipContent>
      </HybridTooltip>
    </TooltipProvider>
  );

  // 转移按钮组件
  const TransferButton = ({ hash }: { hash: string }) => (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            size="icon"
            variant="ghost"
            className="h-8 w-8 rounded-full"
            onClick={() => handleRetryTransfer(hash)}
          >
            <CircleArrowRight className="h-4 w-4" />
          </Button>
        </TooltipTrigger>
        <TooltipContent>转移文件</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );

  // 写操作可能在删组后才返回。同步更新判断依据，避免组数变化重启首次请求、查到已删的订阅。
  const updateReleaseGroups = useCallback((groups: ReleaseGroupSubscription[]) => {
    // 删至单组后不再取总览。旧总览也可能缺少修改集数定位后才识别出的文件。
    if (groups.length > 1) {
      checkProgressOnFirstRead.current = null;
    } else if (hasMultipleGroups.current && groups.length === 1) {
      const id = groups[0].subscriptionID;
      checkProgressOnFirstRead.current = pendingHashes.current.has(id) ? null : id;
    }
    hasMultipleGroups.current = groups.length > 1;
    setCurReleaseGroups(groups);
  }, []);

  const clearOverview = useCallback(() => {
    overviewFailed.current = false;
    overviewPending.current.clear();
    setEpisodesData(null);
    setViewMode("group");
  }, []);

  const fetchEpisodesOverview = useCallback(async (targetSubID: string) => {
    if (!targetSubID) return;
    overviewRequest.current?.abort();
    const request = new AbortController();
    overviewRequest.current = request;
    const { signal } = request;
    try {
      setEpisodesLoading(true);
      // 首页可能过滤了停用组。先用同季的完整组列表确认是否需要计算单集总览。
      if (!hasMultipleGroups.current) {
        const cards = await subscriptionAPI.listBangumisBase(
          { name: bangumi.bangumiName, season: bangumi.season }, signal
        ).catch(() => []); // 摘要不可用时通过剧集接口取完整分组。
        if (signal.aborted) return;
        const groups = cards.find((card) => card.season === bangumi.season)?.releaseGroups;
        if (groups?.length === 1) {
          updateReleaseGroups(groups);
          clearOverview();
          return;
        }
      }
      const data = await subscriptionAPI.getBangumiEpisodes(targetSubID, signal);
      if (signal.aborted) return;
      overviewFailed.current = false;
      overviewPending.current = pendingInOverview(data);
      setEpisodesData(data);
      if (data.releaseGroups.length > 0) updateReleaseGroups(data.releaseGroups);
      if (data.releaseGroups.length < 2) setViewMode("group");
    } catch (error) {
      if (!signal.aborted) {
        overviewFailed.current = true;
        console.error("获取剧集总览失败", error);
      }
    } finally {
      if (!signal.aborted) setEpisodesLoading(false);
    }
  }, [bangumi.bangumiName, bangumi.season, updateReleaseGroups, clearOverview]);

  useEffect(() => {
    fetchEpisodesOverview(selectedSubscriptionID);
    return () => overviewRequest.current?.abort();
  }, [selectedSubscriptionID, fetchEpisodesOverview]);

  const updateTorrents = useCallback(async () => {
    if (!subscriptionID || torrentRequestRef.current) return;
    const request = new AbortController();
    torrentRequestRef.current = request;
    try {
      setIsUpdating(true);
      const torrentList = await subscriptionAPI.getBangumiTorrents(
        subscriptionID,
        request.signal
      );
      if (request.signal.aborted) return;
      setTorrentLoadError(null);
      torrentLoadErrorRef.current = null;
      // 首次成功读取后以文件快照为准，迟到的总览不能重新加入已消费的变化。
      const pending = pendingHashes.current.get(subscriptionID) ?? overviewPending.current.get(subscriptionID);
      const checkProgress = checkProgressOnFirstRead.current === subscriptionID;
      if (checkProgress) checkProgressOnFirstRead.current = null;
      const transferred = torrentList.some((torrent) =>
        torrent.status === TorrentStatusSet.Transferred && (checkProgress || pending?.has(torrent.hash))
      );
      pendingHashes.current.set(subscriptionID, new Set(
        torrentList.filter((t) => t.status !== TorrentStatusSet.Transferred).map((t) => t.hash)
      ));
      setFileList({ subscriptionID, rows: torrentList });
      if (transferred) fetchEpisodesOverview(subscriptionID);
    } catch (error) {
      if (request.signal.aborted) return;
      const description = extractErrorMessage(
        error,
        "无法从 qBittorrent 获取种子信息"
      );
      setTorrentLoadError(description);
      if (torrentLoadErrorRef.current !== description) {
        toast({
          title: "获取 qBittorrent 信息失败",
          description,
          variant: "destructive",
        });
      }
      torrentLoadErrorRef.current = description;
    } finally {
      if (torrentRequestRef.current === request) {
        torrentRequestRef.current = null;
        setIsUpdating(false);
      }
    }
  }, [subscriptionID, fetchEpisodesOverview, toast]);

  const filesOpen = viewMode === "group" && activeTab === "files" && !!subscriptionID;
  const refreshInterval = torrents.some((t) => t.status === TorrentStatusSet.Downloading)
    ? 1000 : 10000;
  useVisibleInterval(updateTorrents, filesOpen && !detailHash ? refreshInterval : null);

  // 头部和配置共用详情，同一订阅内切换选项卡不重启请求或丢失草稿。
  useEffect(() => {
    if (!subscriptionID) return;
    const request = new AbortController();
    const { signal } = request;
    setDetailLoading(true);
    subscriptionAPI.getBangumi(subscriptionID, signal).then((detail) => {
      if (!signal.aborted) setBangumiDetails(detail);
    }).catch((error) => {
      if (signal.aborted) return;
      toast({ title: "获取番剧详情失败", description: extractErrorMessage(error), variant: "destructive" });
    }).finally(() => {
      if (!signal.aborted) setDetailLoading(false);
    });
    return () => request.abort();
  }, [detailAttempt, subscriptionID, toast]);

  const changeTab = (tab: string) => {
    if (tab === "config" && !bangumiDetails && !detailLoading) {
      setDetailAttempt((attempt) => attempt + 1);
    }
    setActiveTab(tab);
  };

  const loadPreview = useCallback(async () => {
    const view = currentView.current;
    if (view?.tab !== "preview" || view.subscriptionID !== subscriptionID) return;
    view.preview?.abort();
    const request = new AbortController();
    view.preview = request;
    const { signal } = request;
    setTabBusy(true);
    try {
      const matches = await subscriptionAPI.getRSSMatch(subscriptionID, signal);
      if (signal.aborted) return;
      setRssMatches(matches);
      setSelectedItems((items) => {
        if (!items.length) return items;
        const available = new Set(matches.map((item) => item.guid));
        return items.filter((guid) => available.has(guid));
      });
    } catch (error) {
      if (!signal.aborted) toast({ title: "加载预览数据失败", description: extractErrorMessage(error), variant: "destructive" });
    } finally {
      if (!signal.aborted) setTabBusy(false);
    }
  }, [subscriptionID, toast]);

  // 离开视图时同步撤销读取和写后回调的归属，保留各组最后一次读到的待转移状态。
  useLayoutEffect(() => {
    const request = new AbortController();
    const view: DetailView = {
      subscriptionID, signal: request.signal, refreshFiles: updateTorrents,
      tab: viewMode === "group" ? activeTab : null,
    };
    currentView.current = view;
    setTabBusy(viewMode === "group" && !!subscriptionID && activeTab !== "config");
    setSelectedItems((items) => items.length ? [] : items);
    setRssMatches((rows) => rows.length ? [] : rows);
    setFileList(null);
    setTorrentLoadError(null);
    torrentLoadErrorRef.current = null;
    return () => {
      request.abort();
      view.preview?.abort();
      currentView.current = null;
      torrentRequestRef.current?.abort();
      torrentRequestRef.current = null;
    };
  }, [activeTab, subscriptionID, updateTorrents, viewMode]);

  useEffect(() => {
    if (viewMode !== "group" || !subscriptionID || activeTab === "config") return;
    const view = currentView.current;
    if (!view) return;
    if (activeTab === "preview") {
      void loadPreview();
      return;
    }
    void updateTorrents().finally(() => {
      if (!view.signal.aborted) setTabBusy(false);
    });
  }, [activeTab, loadPreview, subscriptionID, updateTorrents, viewMode]);

  // 内部处理字幕组选择
  const handleReleaseGroupClick = (
    groupName: string,
    nextSubscriptionID: string,
    e: React.MouseEvent
  ) => {
    e.stopPropagation();
    const isSameGroup =
      nextSubscriptionID === subscriptionID && selectedSubGroup === groupName;
    setViewMode("group");
    if (isSameGroup) {
      return;
    }
    setSelectedSubGroup(groupName);
    setSubscriptionID(nextSubscriptionID);
    setDetailHash(null);
    setBangumiDetails(null);
  };

  const handleSaveConfig = async () => {
    const view = currentView.current;
    if (!view || !bangumiDetails || !subscriptionID || !selectedSubGroup) return;

    setTabBusy(true);
    try {
      await trackWrite(subscriptionID, subscriptionAPI.updateSubscription(subscriptionID, {
        active: bangumiDetails.active,
        includeRegs: bangumiDetails.includeRegs,
        excludeRegs: bangumiDetails.excludeRegs,
        priority: bangumiDetails.priority,
        episodeOffset: bangumiDetails.episodeOffset,
        episodeLocation: bangumiDetails.episodeLocation,
        episodeTotalNum: bangumiDetails.episodeTotalNum || 0,
        airWeekday: bangumiDetails.airWeekday || 0,
      }));

      toast({
        title: "配置已保存",
        description: `已成功保存 ${selectedSubGroup} 的配置信息`,
      });
      void loadPreview();
      // 修改集数偏移或优先级也会影响多组总览。
      if (currentView.current) {
        await fetchEpisodesOverview(currentView.current.subscriptionID);
      }
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "保存配置失败",
        description: description,
        variant: "destructive",
      });
    } finally {
      if (!view.signal.aborted) setTabBusy(false);
    }
  };

  const refreshAfterFileChange = async (targetID: string, hash: string) => {
    const view = currentView.current;
    if (!view) return;
    // 已补读整季总览，只消费本次手动操作的键，其他文件仍需识别自动转移。
    pendingHashes.current.get(targetID)?.delete(hash);
    overviewPending.current.get(targetID)?.delete(hash);
    if (view.tab === "files" && view.subscriptionID === targetID) {
      torrentRequestRef.current?.abort();
      torrentRequestRef.current = null;
      void view.refreshFiles();
    }
    await fetchEpisodesOverview(view.subscriptionID);
  };

  const handleRetryTransfer = async (hash: string, targetID = subscriptionID) => {
    try {
      await trackWrite(targetID, subscriptionAPI.transferTorrent(hash));
      toast({
        title: "文件转移重试",
        description: "已重新转移文件",
      });
      await refreshAfterFileChange(targetID, hash);
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "文件转移重试失败",
        description: description,
        variant: "destructive",
      });
    }
  };

  const handleDeleteFile = async (
    name: string,
    hash: string,
    deleteSourceFile: boolean,
    targetID = subscriptionID
  ) => {
    try {
      await trackWrite(targetID, subscriptionAPI.deleteTorrent(hash, deleteSourceFile));
      toast({
        title: "文件删除成功",
        description: `已删除 ${name} 的 ${
          deleteSourceFile ? "源文件和媒体文件" : "媒体文件"
        }`,
      });
      await refreshAfterFileChange(targetID, hash);
    } catch (error) {
      toast({
        title: "文件删除失败",
        description: String(error),
        variant: "destructive",
      });
    }
  };

  const requestDeleteFile = (
    name: string,
    hash: string,
    deleteSourceFile: boolean,
    isCollection: boolean,
    targetID: string
  ) => {
    if (isCollection) {
      setCollectionDeleteTarget({ name, hash, deleteSourceFile, subscriptionID: targetID });
      return;
    }
    handleDeleteFile(name, hash, deleteSourceFile, targetID);
  };

  // 添加格式化下载速度的函数
  const formatSpeed = (bytesPerSecond: number): string => {
    if (bytesPerSecond === 0) return "0 B/s";
    const units = ["B/s", "KiB/s", "MiB/s", "GiB/s"];
    const exponent = Math.min(
      Math.floor(Math.log(bytesPerSecond) / Math.log(1024)),
      units.length - 1
    );
    const value = (bytesPerSecond / Math.pow(1024, exponent)).toFixed(2);
    return `${value} ${units[exponent]}`;
  };

  // 处理立即执行按钮点击
  const handleRunTaskNow = async () => {
    const view = currentView.current;
    if (!view || !subscriptionID) return;
    setTabBusy(true);
    try {
      await trackWrite(subscriptionID, subscriptionAPI.handleSubscription(subscriptionID));
      await loadPreview();

      toast({
        title: "RSS检测下载",
        description: "已完成RSS订阅项检测下载",
      });
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "RSS检测失败",
        description: description,
        variant: "destructive",
      });
    } finally {
      if (!view.signal.aborted) setTabBusy(false);
    }
  };

  // 处理批量标记
  const handleBatchMark = async (processed: boolean) => {
    const view = currentView.current;
    if (!view || !subscriptionID) return;
    const present = new Set(rssMatches.map((item) => item.guid));
    const guids = selectedItems.filter((guid) => present.has(guid));
    if (!guids.length) return;

    setTabBusy(true);
    try {
      await trackWrite(subscriptionID, subscriptionAPI.markRSSRecord(subscriptionID, guids, processed));
      if (!view.signal.aborted) {
        const marked = new Set(guids);
        setRssMatches((rows) =>
          rows.map((item) => marked.has(item.guid) ? { ...item, processed } : item)
        );
        setSelectedItems([]);
      } else {
        await loadPreview();
      }

      toast({
        title: "批量标记已更新",
        description: `已将 ${guids.length} 个项目标记为${
          processed ? "已处理" : "未处理"
        }`,
      });
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "批量标记更新失败",
        description: description,
        variant: "destructive",
      });
    } finally {
      if (!view.signal.aborted) setTabBusy(false);
    }
  };

  const openDeleteSubscriptionDialog = (
    targetID: string,
    targetGroupName: string
  ) => {
    setDeleteFilesChecked(false);
    setDeleteTarget({
      subscriptionID: targetID,
      releaseGroup: targetGroupName,
    });
  };

  // 处理删除订阅
  const handleDeleteSubscription = async (
    targetID: string,
    targetGroupName: string,
    shouldDeleteFiles: boolean = false
  ) => {
    if (!targetID || deleting || writes.some(write => write.id === targetID)) return;

    setDeleting(true);
    try {
      await subscriptionAPI.deleteSubscription(targetID, shouldDeleteFiles);

      toast({
        title: "删除成功",
        description: `已删除 ${
          bangumiDetails?.name || bangumi.bangumiName
        } 的 ${targetGroupName} 订阅`,
      });

      const bangumiBases = await subscriptionAPI.listBangumisBase({
        name: bangumiDetails?.name || bangumi.bangumiName,
        season: bangumiDetails?.season ?? bangumi.season,
      });
      if (!bangumiBases[0]?.releaseGroups.length) {
        onClose();
        return;
      }

      const remainingGroups = bangumiBases[0].releaseGroups;
      updateReleaseGroups(remainingGroups);

      let nextSubID = subscriptionID;
      if (targetID === subscriptionID) {
        const nextGroup = remainingGroups[0];
        nextSubID = nextGroup.subscriptionID;
        setSubscriptionID(nextGroup.subscriptionID);
        setSelectedSubGroup(nextGroup.releaseGroup);
        setBangumiDetails(null);
      }

      if (remainingGroups.length < 2) {
        overviewRequest.current?.abort();
        setEpisodesLoading(false);
        clearOverview();
      } else {
        await fetchEpisodesOverview(nextSubID);
      }
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "删除失败",
        description: description,
        variant: "destructive",
      });
    } finally {
      setDeleteTarget(null);
      setDeleting(false);
    }
  };

  return (
    <>
      <div
        className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/20 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-300 motion-safe:ease-out"
        onClick={(e) => {
          e.stopPropagation();
          onClose();
        }}
      >
        <div
          className="subscription-detail-card shadow-xl bg-background rounded-xl scrollbar-hide motion-safe:animate-in motion-safe:slide-in-from-top-2.5 motion-safe:duration-300 motion-safe:ease-out"
          style={{
            width: "min(92dvw, 1000px)",
            maxHeight: "92dvh",
            overflow: "auto",
          }}
          onClick={(e) => e.stopPropagation()}
        >
          <Card className="border-primary/10 rounded-xl overflow-hidden">
            {/* 背景图和信息区域 */}
            <div className="relative">
              {/* 背景图 */}
              {bangumiDetails?.backdropURL && (
                <img
                  key={bangumiDetails.backdropURL}
                  src={bangumiDetails.backdropURL}
                  alt=""
                  onLoad={() => setLoadedBackdrop(bangumiDetails.backdropURL)}
                  className={cn(
                    "pointer-events-none absolute inset-0 h-full w-full object-cover object-top blur-[5px] motion-safe:transition-opacity motion-safe:duration-300",
                    loadedBackdrop === bangumiDetails.backdropURL ? "opacity-70" : "opacity-0"
                  )}
                />
              )}

              {/* 内容区域 */}
              <div className="relative flex p-4 md:p-6 pb-6 md:pb-8">
                {/* 海报 */}
                <div className="w-[120px] h-[180px] md:w-[180px] md:h-[270px] rounded-lg overflow-hidden shadow-lg mr-4 md:mr-6 flex-shrink-0">
                  <img
                    src={bangumiDetails?.posterURL || bangumi.posterURL || undefined}
                    alt={bangumiDetails?.name || bangumi.bangumiName}
                    className="w-full h-full object-cover"
                  />
                </div>

                {/* 番剧信息 */}
                <div className="min-w-0 flex-1 flex flex-col md:justify-between">
                  <div>
                    {/* 标题和关闭按钮 */}
                    <div className="flex justify-between items-start">
                      <h3 className="text-lg md:text-3xl font-bold text-foreground truncate pr-2">
                        {bangumiDetails?.name || bangumi.bangumiName}{" "}
                        <span className="text-muted-foreground text-sm md:text-base">
                          {bangumiDetails?.year
                            ? `(${bangumiDetails.year})`
                            : ""}
                        </span>
                      </h3>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="rounded-full text-foreground hover:text-foreground hover:bg-muted"
                        onClick={(e) => {
                          e.stopPropagation();
                          onClose();
                        }}
                      >
                        <X className="h-5 w-5" />
                      </Button>
                    </div>

                    {/* 标签 */}
                    {bangumiDetails?.genres && (
                      <div className="flex flex-wrap gap-1 md:gap-2 my-2 md:my-3">
                        {bangumiDetails.genres.split(",").map((tag, index) => (
                          <Badge
                            key={index}
                            variant="secondary"
                            className="bg-primary/20 text-primary border-none px-2 md:px-3 py-0.5 md:py-1 text-xs md:text-sm"
                          >
                            {tag.trim()}
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>

                  {/* 剧情简介 */}
                  <div className="mt-3" style={{ marginBottom: "0" }}>
                    <h4 className="font-bold text-foreground mb-2">剧情简介</h4>
                    {bangumiDetails?.overview && (
                      <p
                        className={cn(
                          "overview-text",
                          bangumiDetails.overview.length > 300
                            ? "text-[0.7rem] md:text-[0.85rem]"
                            : "text-[0.75rem] md:text-[0.95rem]",
                          "leading-[1.4] md:leading-[1.5]",
                          "max-h-[5em] md:max-h-[7em]"
                        )}
                        style={{
                          minHeight: "2em",
                          height: "auto",
                          overflow: "auto",
                          paddingRight: "10px",
                        }}
                      >
                        {bangumiDetails.overview}
                      </p>
                    )}
                  </div>
                </div>
              </div>
            </div>

            <CardContent className="p-6">
              <div className="mb-5">
                <div className="flex flex-wrap justify-between items-center mb-3">
                  <h4 className="font-medium flex items-center gap-1 mb-2 md:mb-0">
                    <Star className="h-4 w-4 text-blue-400" />
                    字幕组
                  </h4>
                  {viewMode === "group" && selectedSubGroup && (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="text-destructive hover:text-destructive hover:bg-destructive/10 text-xs md:text-sm"
                      onClick={() =>
                        openDeleteSubscriptionDialog(
                          subscriptionID,
                          selectedSubGroup
                        )
                      }
                      disabled={loading}
                    >
                      <Trash2 className="h-3 w-3 md:h-4 md:w-4 mr-1" />
                      删除订阅
                    </Button>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2 overflow-x-auto pb-2">
                  {curReleaseGroups.map((group) => (
                    <button
                      key={group.subscriptionID}
                      onClick={(e) =>
                        handleReleaseGroupClick(
                          group.releaseGroup,
                          group.subscriptionID,
                          e
                        )
                      }
                      className={cn(
                        "rounded-lg px-3 py-1 text-xs transition-all duration-200",
                        viewMode === "group" &&
                          subscriptionID === group.subscriptionID
                          ? group.active
                            ? "bg-primary/20 text-primary border-2 border-primary font-medium shadow-sm"
                            : "bg-white text-gray-700 border-2 border-blue-300 font-medium shadow-sm"
                          : group.active
                          ? "bg-primary/10 text-primary border border-primary/20"
                          : "bg-white text-muted-foreground border border-muted"
                      )}
                    >
                      {group.releaseGroup} ({group.lastAirEpisode}/
                      {group.episodeTotalNum})
                    </button>
                  ))}
                  {curReleaseGroups.length > 1 && (
                    <button
                      type="button"
                      onClick={() => {
                        setViewMode("overview");
                        if (overviewFailed.current && !episodesLoading) void fetchEpisodesOverview(subscriptionID);
                      }}
                      className={cn(
                        "ml-auto inline-flex items-center gap-1.5 rounded-lg px-3 py-1 text-xs transition-all duration-200",
                        viewMode === "overview"
                          ? "bg-primary/20 text-primary border-2 border-primary font-medium shadow-sm"
                          : "bg-muted/50 text-foreground border border-border hover:bg-muted"
                      )}
                    >
                      <LayoutGrid className="h-3.5 w-3.5" />
                      剧集管理
                      {(episodesData?.duplicateEpisodeCount ?? 0) > 0 && (
                        <span
                          aria-label="存在重复单集"
                          className="h-2 w-2 rounded-full bg-amber-500"
                        />
                      )}
                    </button>
                  )}
                </div>
              </div>

              {viewMode === "overview" ? (
                <EpisodeOverviewPanel
                  data={episodesData}
                  loading={episodesLoading}
                  releaseGroups={curReleaseGroups}
                  onDeleteGroup={(group, label) =>
                    openDeleteSubscriptionDialog(
                      group.subscriptionID,
                      label || group.releaseGroup
                    )
                  }
                  onDeleteFile={requestDeleteFile}
                  onTransferFile={handleRetryTransfer}
                />
              ) : (
              <Tabs
                value={activeTab}
                onValueChange={changeTab}
                orientation={isMobile ? "horizontal" : "vertical"}
                className="grid grid-cols-1 gap-4 md:grid-cols-[12rem_minmax(0,1fr)] md:gap-6"
              >
                <div className="min-w-0 md:border-r md:pr-6">
                  <h4 className="mb-3 text-sm font-medium text-muted-foreground">
                    详情选项
                  </h4>
                  <TabsList
                    aria-label="详情选项"
                    className="flex h-auto w-full flex-nowrap items-center justify-start gap-1 overflow-x-auto bg-transparent p-0 scrollbar-hide md:flex-col md:items-stretch md:gap-2 md:overflow-visible"
                  >
                    {detailTabs.map(({ value, label, icon: Icon }) => (
                      <TabsTrigger
                        key={value}
                        value={value}
                        className={cn(
                          "shrink-0 whitespace-nowrap gap-1 rounded-lg px-2 py-1.5 text-sm font-medium",
                          "sm:gap-1.5 sm:px-3 sm:py-2",
                          "md:w-full md:justify-start md:gap-2",
                          "hover:bg-muted focus-visible:ring-inset focus-visible:ring-offset-0",
                          "data-[state=active]:bg-transparent data-[state=active]:bg-gradient-to-r data-[state=active]:from-primary/20 data-[state=active]:to-blue-500/20 data-[state=active]:text-primary"
                        )}
                      >
                        <Icon aria-hidden="true" className="h-4 w-4 shrink-0" />
                        <span>{label}</span>
                      </TabsTrigger>
                    ))}
                  </TabsList>
                </div>

                <div className="min-h-[400px] min-w-0 animate-tab-change">
                  <TabsContent
                    value="config"
                    className="mt-0 ml-0 min-h-[550px] animate-in fade-in duration-300"
                  >
                    {loading && (
                      <div className="flex justify-center items-center h-[50dvh] md:h-[550px]">
                        加载中...
                      </div>
                    )}
                    {!loading && !bangumiDetails && (
                      <Button variant="outline" onClick={() => setDetailAttempt((attempt) => attempt + 1)}>
                        重新获取番剧详情
                      </Button>
                    )}
                    {!loading && bangumiDetails && (
                      <div className="space-y-4">
                        <div className="flex items-center justify-between">
                          <Label
                            htmlFor={`enabled-${subscriptionID}-${selectedSubGroup}`}
                          >
                            订阅状态
                          </Label>
                          <Switch
                            id={`enabled-${subscriptionID}-${selectedSubGroup}`}
                            checked={bangumiDetails.active}
                            onCheckedChange={(active) =>
                              setBangumiDetails((prev) => ({
                                ...prev!,
                                active,
                              }))
                            }
                          />
                        </div>

                        <MatchInput
                          label="包含匹配"
                          items={bangumiDetails.includeRegs}
                          placeholder="添加包含匹配条件"
                          onChange={(items) =>
                            setBangumiDetails((prev) => ({
                              ...prev!,
                              includeRegs: items,
                            }))
                          }
                        />

                        <MatchInput
                          label="排除匹配"
                          items={bangumiDetails.excludeRegs}
                          placeholder="添加排除匹配条件"
                          onChange={(items) =>
                            setBangumiDetails((prev) => ({
                              ...prev!,
                              excludeRegs: items,
                            }))
                          }
                        />

                        <div className="grid grid-cols-2 gap-4">
                          <div className="space-y-2">
                            <Label
                              htmlFor={`priority-${subscriptionID}-${selectedSubGroup}`}
                            >
                              优先级
                            </Label>
                            <Input
                              id={`priority-${subscriptionID}-${selectedSubGroup}`}
                              type="number"
                              value={bangumiDetails.priority}
                              onChange={(e) =>
                                setBangumiDetails((prev) => ({
                                  ...prev!,
                                  priority: parseInt(e.target.value),
                                }))
                              }
                              className="rounded-xl"
                            />
                          </div>
                          <div className="space-y-2">
                            <Label
                              htmlFor={`offset-${subscriptionID}-${selectedSubGroup}`}
                            >
                              集数偏移
                            </Label>
                            <Input
                              id={`offset-${subscriptionID}-${selectedSubGroup}`}
                              type="number"
                              value={bangumiDetails.episodeOffset}
                              onChange={(e) =>
                                setBangumiDetails((prev) => ({
                                  ...prev!,
                                  episodeOffset: Number(e.target.value),
                                }))
                              }
                              className="rounded-xl"
                            />
                          </div>
                          <div className="space-y-2">
                            <Label
                              htmlFor={`total-${subscriptionID}-${selectedSubGroup}`}
                            >
                              总集数
                            </Label>
                            <Input
                              id={`total-${subscriptionID}-${selectedSubGroup}`}
                              type="number"
                              value={bangumiDetails?.episodeTotalNum || 0}
                              onChange={(e) =>
                                setBangumiDetails((prev) => ({
                                  ...prev!,
                                  episodeTotalNum:
                                    Number(e.target.value) * 1,
                                }))
                              }
                              className="rounded-xl"
                            />
                          </div>
                          <div className="space-y-2">
                            <Label
                              htmlFor={`weekday-${subscriptionID}-${selectedSubGroup}`}
                            >
                              更新星期
                            </Label>
                            <select
                              id={`weekday-${subscriptionID}-${selectedSubGroup}`}
                              value={bangumiDetails?.airWeekday || 0}
                              onChange={(e) =>
                                setBangumiDetails((prev) => ({
                                  ...prev!,
                                  airWeekday: Number(e.target.value),
                                }))
                              }
                              className="flex h-10 w-full rounded-xl border border-input bg-background px-3 py-2 text-sm ring-offset-background file:border-0 file:bg-transparent file:text-sm file:font-medium placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
                            >
                              <option value={0}>周日</option>
                              <option value={1}>周一</option>
                              <option value={2}>周二</option>
                              <option value={3}>周三</option>
                              <option value={4}>周四</option>
                              <option value={5}>周五</option>
                              <option value={6}>周六</option>
                            </select>
                          </div>
                        </div>

                        <EpisodePositionInput
                          value={bangumiDetails.episodeLocation}
                          onChange={(value) =>
                            setBangumiDetails((prev) => ({
                              ...prev!,
                              episodeLocation: value,
                            }))
                          }
                        />

                        <Button
                          className="w-full rounded-xl bg-gradient-to-r from-primary to-blue-500 anime-button mt-8"
                          onClick={handleSaveConfig}
                          disabled={loading}
                        >
                          <Save className="mr-2 h-4 w-4" />
                          保存配置
                        </Button>
                      </div>
                    )}
                  </TabsContent>

                  <TabsContent
                    value="preview"
                    className="mt-0 ml-0 min-h-[550px] animate-in fade-in duration-300"
                  >
                    <div className="space-y-4">
                      <div className="flex flex-row justify-between items-center">
                        <div className="flex items-center gap-1">
                          <h4 className="font-bold text-sm md:text-base">
                            {selectedSubGroup}
                            <span className="hidden md:inline">
                              {" "}
                              RSS订阅项
                            </span>
                          </h4>
                          <HoverCard>
                            <HoverCardTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-4 w-4 sm:h-6 sm:w-6 rounded-full hover:bg-muted p-0 ml-0.5 mr-1.5"
                              >
                                <Info className="h-4 w-4 text-muted-foreground" />
                              </Button>
                            </HoverCardTrigger>
                            <HoverCardContent
                              className="w-[400px]"
                              align="start"
                              side="right"
                            >
                              <div className="space-y-2">
                                <h4 className="font-medium">状态说明</h4>
                                <div className="text-sm space-y-1.5 text-muted-foreground">
                                  <div className="flex items-center gap-3">
                                    <Badge
                                      variant="outline"
                                      className="w-[58px] justify-center rounded-full bg-primary/10 text-primary border-primary/20"
                                    >
                                      匹配
                                    </Badge>
                                    <span>
                                      表示该项目符合您设置的匹配规则
                                    </span>
                                  </div>
                                  <div className="flex items-center gap-3">
                                    <Badge
                                      variant="outline"
                                      className="w-[58px] justify-center rounded-full bg-muted text-muted-foreground"
                                    >
                                      不匹配
                                    </Badge>
                                    <span>
                                      表示该项目不符合匹配规则，将被忽略
                                    </span>
                                  </div>
                                  <div className="flex items-center gap-3">
                                    <Badge
                                      variant="outline"
                                      className="w-[58px] justify-center rounded-full bg-green-500/10 text-green-500 border-green-500/20"
                                    >
                                      已处理
                                    </Badge>
                                    <span>
                                      表示该项目已被下载或手动标记为已处理
                                    </span>
                                  </div>
                                  <div className="flex items-center gap-3">
                                    <Badge
                                      variant="outline"
                                      className="w-[58px] justify-center rounded-full bg-yellow-500/10 text-yellow-500 border-yellow-500/20"
                                    >
                                      未处理
                                    </Badge>
                                    <span>
                                      表示该项目尚未处理，可能会在下次检测时下载
                                    </span>
                                  </div>
                                </div>
                              </div>
                            </HoverCardContent>
                          </HoverCard>
                        </div>
                        <div className="flex items-center gap-1 shrink-0">
                          {selectedItems.length > 0 && (
                            <>
                              <Button
                                size="sm"
                                variant="outline"
                                className="rounded-xl text-xs sm:text-sm sm:flex-none whitespace-nowrap"
                                onClick={() => handleBatchMark(true)}
                                disabled={loading}
                              >
                                <CheckSquare className="h-4 w-4 -mr-1" />
                                <span className="hidden sm:inline -mr-1">
                                  标记已处理
                                </span>
                                <span>({selectedItems.length})</span>
                              </Button>
                              <Button
                                size="sm"
                                variant="outline"
                                className="rounded-xl text-xs sm:text-sm sm:flex-none whitespace-nowrap"
                                onClick={() => handleBatchMark(false)}
                                disabled={loading}
                              >
                                <CircleSlash className="h-4 w-4 -mr-1" />
                                <span className="hidden sm:inline -mr-1">
                                  标记未处理
                                </span>
                                <span>({selectedItems.length})</span>
                              </Button>
                            </>
                          )}
                          <TooltipProvider>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <Button
                                  size="sm"
                                  className="rounded-xl anime-button text-xs sm:text-sm whitespace-nowrap"
                                  onClick={handleRunTaskNow}
                                  disabled={loading}
                                >
                                  <Play
                                    className={cn(
                                      "h-4 w-4 sm:h-4 sm:w-4 mr-1",
                                      loading && "animate-spin"
                                    )}
                                  />
                                  <span className="hidden sm:inline">
                                    立即执行
                                  </span>
                                </Button>
                              </TooltipTrigger>
                              <TooltipContent
                                side="top"
                                className="text-xs max-w-[150px] whitespace-normal break-words"
                              >
                                立即检查RSS链接并下载未处理但已匹配的种子
                              </TooltipContent>
                            </Tooltip>
                          </TooltipProvider>
                        </div>
                      </div>

                      {loading && (
                        <div className="flex justify-center items-center h-[450px]">
                          加载中...
                        </div>
                      )}
                      {!loading && rssMatches.length > 0 && (
                        <div className="relative">
                          <ScrollArea className="h-[50dvh] md:h-[450px]">
                            <div className="space-y-2">
                              {/* 全选/全不选按钮区域 */}
                              <div className="flex gap-2 mb-2">
                                <Button
                                  size="sm"
                                  variant="outline"
                                  className="rounded-xl text-xs"
                                  onClick={() =>
                                    setSelectedItems(
                                      rssMatches.map((item) => item.guid)
                                    )
                                  }
                                  disabled={rssMatches.length === 0}
                                >
                                  全选
                                </Button>
                                {selectedItems.length > 0 && (
                                  <Button
                                    size="sm"
                                    variant="outline"
                                    className="rounded-xl text-xs"
                                    onClick={() => setSelectedItems([])}
                                  >
                                    全不选
                                  </Button>
                                )}
                              </div>
                              {/* 订阅项内容块 */}
                              {rssMatches.map((item, index) => (
                                <div
                                  key={index}
                                  className="rounded-xl border p-2.5 text-sm transition-all duration-200"
                                >
                                  <div className="flex flex-col gap-2 md:flex-row md:items-center md:justify-between md:gap-3">
                                    <div className="flex min-w-0 flex-1 items-start gap-2 md:items-center">
                                      <Checkbox
                                        id={`select-${item.guid}`}
                                        className="mt-0.5 shrink-0 md:mt-0"
                                        checked={selectedItems.includes(
                                          item.guid
                                        )}
                                        onCheckedChange={(checked) => {
                                          setSelectedItems((prev) =>
                                            checked
                                              ? [...prev, item.guid]
                                              : prev.filter(
                                                  (id) => id !== item.guid
                                                )
                                          );
                                        }}
                                      />
                                      <span
                                        className={cn(
                                          "min-w-0 flex-1 leading-snug [overflow-wrap:anywhere]",
                                          item.processed &&
                                            "text-muted-foreground"
                                        )}
                                      >
                                        {item.title || item.guid}
                                      </span>
                                    </div>
                                    <div className="flex shrink-0 items-center justify-between gap-2 pl-6 md:justify-end md:pl-0">
                                      {item.publishedAt && (
                                        <span className="whitespace-nowrap text-xs text-muted-foreground md:w-32 md:text-center">
                                          {formatDate(item.publishedAt)}
                                        </span>
                                      )}
                                      <div className="ml-auto flex shrink-0 items-center gap-2 md:ml-0">
                                        <Badge
                                          variant="outline"
                                          className={cn(
                                            "w-[58px] justify-center rounded-full",
                                            item.match
                                              ? "bg-primary/10 text-primary border-primary/20"
                                              : "bg-muted text-muted-foreground"
                                          )}
                                        >
                                          {item.match ? "匹配" : "不匹配"}
                                        </Badge>
                                        <Badge
                                          variant="outline"
                                          className={cn(
                                            "w-[58px] justify-center rounded-full",
                                            item.processed
                                              ? "bg-green-500/10 text-green-500 border-green-500/20"
                                              : "bg-yellow-500/10 text-yellow-500 border-yellow-500/20"
                                          )}
                                        >
                                          {item.processed
                                            ? "已处理"
                                            : "未处理"}
                                        </Badge>
                                      </div>
                                    </div>
                                  </div>
                                </div>
                              ))}
                            </div>
                          </ScrollArea>
                        </div>
                      )}
                      {!loading && rssMatches.length === 0 && (
                        <div className="flex justify-center items-center h-[450px] text-muted-foreground">
                          无RSS订阅项，请稍后再试
                        </div>
                      )}
                    </div>
                  </TabsContent>

                  <TabsContent
                    value="files"
                    className="mt-0 ml-0 min-h-[550px] animate-in fade-in duration-300"
                  >
                    <div className="space-y-4">
                      <div className="flex items-center gap-2">
                        <h4 className="font-medium">
                          {selectedSubGroup} 媒体文件
                        </h4>
                        <HoverCard>
                          <HoverCardTrigger asChild>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-6 w-6 rounded-full hover:bg-muted"
                            >
                              <Info className="h-4 w-4 text-muted-foreground" />
                            </Button>
                          </HoverCardTrigger>
                          <HoverCardContent
                            className="w-[320px]"
                            align="start"
                            side="right"
                          >
                            <div className="space-y-2">
                              <h4 className="font-medium">状态图标说明</h4>
                              <div className="text-sm space-y-2 text-muted-foreground">
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CircleArrowDown className="w-5 h-5 text-green-500" />
                                  </div>
                                  <span>已下载完成</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CheckCircle2 className="w-5 h-5 text-green-500" />
                                  </div>
                                  <span>已入库生效</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CheckCircle2 className="w-5 h-5 text-amber-500" />
                                  </div>
                                  <span>部分入库（合集部分集数已被覆盖）</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CircleSlash className="w-5 h-5 text-muted-foreground" />
                                  </div>
                                  <span>未生效 / 已被其他字幕组覆盖</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CircleX className="w-5 h-5 text-yellow-500" />
                                  </div>
                                  <span>未知状态，程序异常</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <PauseCircle className="w-5 h-5 text-gray-500" />
                                  </div>
                                  <span>下载已暂停</span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CircleArrowDown className="w-5 h-5 text-destructive" />
                                  </div>
                                  <span>
                                    下载失败，鼠标悬浮在图标上查看原因
                                  </span>
                                </div>
                                <div className="flex items-center gap-3">
                                  <div className="w-8 h-8 flex items-center justify-center">
                                    <CircleAlert className="w-5 h-5 text-destructive" />
                                  </div>
                                  <span>
                                    转移失败，鼠标悬浮在图标上查看原因
                                  </span>
                                </div>
                              </div>
                            </div>
                          </HoverCardContent>
                        </HoverCard>
                      </div>

                      {loading && (
                        <div className="flex justify-center items-center h-[50dvh] md:h-[500px]">
                          加载中...
                        </div>
                      )}
                      {!loading && torrentLoadError && (
                        <Alert variant="destructive">
                          <CircleAlert className="h-4 w-4" />
                          <AlertTitle>获取 qBittorrent 信息失败</AlertTitle>
                          <AlertDescription className="space-y-3 break-words">
                            <p>{torrentLoadError}</p>
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={isUpdating}
                              onClick={() => updateTorrents()}
                            >
                              {isUpdating && (
                                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                              )}
                              重新获取
                            </Button>
                          </AlertDescription>
                        </Alert>
                      )}
                      {!loading && torrents.length > 0 && (
                        <ScrollArea className="h-[50dvh] md:h-[500px]">
                          <div className="space-y-2">
                            {torrents.map((torrent) => (
                              <div
                                key={torrent.hash}
                                className="rounded-xl border p-2 text-sm"
                              >
                                <div className="flex flex-col md:flex-row md:items-center md:justify-between md:gap-2">
                                  <div className="mb-2 min-w-0 flex-1 [overflow-wrap:anywhere] md:mb-0">
                                    <TooltipProvider>
                                      <HybridTooltip>
                                        <HybridTooltipTrigger className="block w-full text-left">
                                          <div className="line-clamp-2 text-primary font-medium">
                                            {torrent.rssGUID}
                                          </div>
                                          <div className="line-clamp-1 text-xs text-muted-foreground bg-muted/50 rounded px-1 py-0.5 mt-0.5">
                                            {torrent.name}
                                          </div>
                                        </HybridTooltipTrigger>
                                        <HybridTooltipContent
                                          side="top"
                                          className="max-w-[300px] md:max-w-[500px] w-auto"
                                        >
                                          <div className="space-y-1">
                                            <div className="font-medium">
                                              RSS订阅项:
                                            </div>
                                            <div className="text-xs break-all">
                                              {torrent.rssGUID}
                                            </div>
                                            <div className="font-medium mt-2">
                                              种子名:
                                            </div>
                                            <div className="text-xs break-all">
                                              {torrent.name}
                                            </div>
                                          </div>
                                        </HybridTooltipContent>
                                      </HybridTooltip>
                                    </TooltipProvider>
                                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                                      <span>
                                        {formatDate(
                                          torrent.createdAt
                                        )}
                                      </span>
                                      <EpisodePreviewBadge
                                        preview={torrent}
                                        collection={torrent.collection}
                                      />
                                      {torrent.duplicated && (
                                        <Badge
                                          variant="outline"
                                          role="button"
                                          tabIndex={0}
                                          onClick={(e) => {
                                            e.stopPropagation();
                                            setViewMode("overview");
                                          }}
                                          onKeyDown={(e) => {
                                            if (
                                              e.key === "Enter" ||
                                              e.key === " "
                                            ) {
                                              e.preventDefault();
                                              e.stopPropagation();
                                              setViewMode("overview");
                                            }
                                          }}
                                          className="cursor-pointer bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/30 hover:bg-amber-500/20 px-1.5 py-0 text-xs"
                                        >
                                          重复
                                        </Badge>
                                      )}
                                    </div>
                                  </div>
                                  <div className="flex items-center justify-end gap-1">
                                    {torrent.status ===
                                    TorrentStatusSet.Downloading ? (
                                      <div className="flex items-center w-40">
                                        <div className="w-24 mr-1">
                                          <Progress
                                            value={torrent.progress * 100}
                                            className="h-2 rounded-full bg-secondary"
                                          />
                                        </div>
                                        <span className="text-xs text-muted-foreground whitespace-nowrap w-20 text-right">
                                          {formatSpeed(
                                            torrent.downloadSpeed
                                          )}
                                        </span>
                                      </div>
                                    ) : torrent.status ===
                                      TorrentStatusSet.DownloadPaused ? (
                                      <StatusTooltip content="已暂停">
                                        <PauseCircle className="w-5 h-5 text-gray-500" />
                                      </StatusTooltip>
                                    ) : torrent.status ===
                                      TorrentStatusSet.DownloadError ? (
                                      <StatusTooltip
                                        content={`下载失败：${torrent.statusDetail}`}
                                      >
                                        <CircleArrowDown className="w-5 h-5 text-destructive" />
                                      </StatusTooltip>
                                    ) : torrent.status ===
                                      TorrentStatusSet.TransferredError ? (
                                      <div className="flex items-center gap-2">
                                        <StatusTooltip
                                          content={`转移失败：${torrent.statusDetail}`}
                                        >
                                          <CircleAlert className="w-5 h-5 text-destructive" />
                                        </StatusTooltip>
                                        {torrent.collection && (
                                          <Button
                                            variant="ghost"
                                            size="icon"
                                            className="h-8 w-8 rounded-full"
                                            aria-label="查看转移详情"
                                            onClick={() => setDetailHash(torrent.hash)}
                                          >
                                            <Eye className="h-4 w-4" />
                                          </Button>
                                        )}
                                      </div>
                                    ) : torrent.status ===
                                      TorrentStatusSet.Downloaded ? (
                                      <StatusTooltip content="已下载">
                                        <CircleArrowDown className="w-5 h-5 text-green-500" />
                                      </StatusTooltip>
                                    ) : torrent.status ===
                                      TorrentStatusSet.Transferred ? (
                                      <TooltipProvider>
                                        <Tooltip>
                                          <TooltipTrigger asChild>
                                            <Button
                                              variant="ghost"
                                              size="icon"
                                              aria-label={
                                                torrent.effectiveStatus ===
                                                "superseded"
                                                  ? torrent.activeReleaseGroup
                                                    ? `未生效：已由 [${torrent.activeReleaseGroup}] 入库`
                                                    : "未生效"
                                                  : torrent.effectiveStatus ===
                                                    "partial"
                                                  ? "部分入库"
                                                  : torrent.effectiveStatus ===
                                                    "none"
                                                  ? "未入库"
                                                  : "已入库"
                                              }
                                              className="w-8 h-8 rounded-full hover:bg-primary/10 group"
                                              onClick={() => setDetailHash(torrent.hash)}
                                            >
                                              {torrent.effectiveStatus ===
                                                "superseded" ||
                                              torrent.effectiveStatus ===
                                                "none" ? (
                                                <>
                                                  <CircleSlash className="w-5 h-5 text-muted-foreground group-hover:hidden" />
                                                  <Eye className="w-5 h-5 text-muted-foreground hidden group-hover:block" />
                                                </>
                                              ) : torrent.effectiveStatus ===
                                                "partial" ? (
                                                <>
                                                  <CheckCircle2 className="w-5 h-5 text-amber-500 group-hover:hidden" />
                                                  <Eye className="w-5 h-5 text-amber-500 hidden group-hover:block" />
                                                </>
                                              ) : (
                                                <>
                                                  <CheckCircle2 className="w-5 h-5 text-green-500 group-hover:hidden" />
                                                  <Eye className="w-5 h-5 text-green-500 hidden group-hover:block" />
                                                </>
                                              )}
                                            </Button>
                                          </TooltipTrigger>
                                          <TooltipContent>
                                            {torrent.effectiveStatus ===
                                            "superseded"
                                              ? torrent.activeReleaseGroup
                                                ? `未生效：已由 [${torrent.activeReleaseGroup}] 入库，点击查看转移详情`
                                                : "未生效：已被其他版本覆盖，点击查看转移详情"
                                              : torrent.effectiveStatus ===
                                                "partial"
                                              ? "部分入库（合集），点击查看转移详情"
                                              : torrent.effectiveStatus ===
                                                "none"
                                              ? "未入库（媒体库文件不存在），点击查看转移详情"
                                              : "已入库，点击查看转移详情"}
                                          </TooltipContent>
                                        </Tooltip>
                                      </TooltipProvider>
                                    ) : (
                                      <StatusTooltip content="未知">
                                        <CircleX className="w-5 h-5 text-yellow-500" />
                                      </StatusTooltip>
                                    )}
                                    {torrentCanTransfer(torrent.status) && (
                                      <TransferButton hash={torrent.hash} />
                                    )}
                                    <DropdownMenu>
                                      <DropdownMenuTrigger asChild>
                                        <Button
                                          size="icon"
                                          variant="ghost"
                                          className="h-6 w-6 rounded-full"
                                        >
                                          <X className="h-3 w-3" />
                                        </Button>
                                      </DropdownMenuTrigger>
                                      <DropdownMenuContent
                                        align="end"
                                        className="w-48 rounded-xl"
                                      >
                                        <DropdownMenuItem
                                          onClick={() =>
                                            handleDeleteFile(
                                              torrent.name,
                                              torrent.hash,
                                              false
                                            )
                                          }
                                        >
                                          删除媒体库文件
                                        </DropdownMenuItem>
                                        <DropdownMenuItem
                                          onClick={() =>
                                            handleDeleteFile(
                                              torrent.name,
                                              torrent.hash,
                                              true
                                            )
                                          }
                                        >
                                          删除源文件与媒体库文件
                                        </DropdownMenuItem>
                                      </DropdownMenuContent>
                                    </DropdownMenu>
                                  </div>
                                </div>
                              </div>
                            ))}
                          </div>
                        </ScrollArea>
                      )}
                      {!loading && !torrentLoadError && torrents.length === 0 && (
                        <div className="flex justify-center items-center h-[50dvh] md:h-[500px] text-muted-foreground">
                          无媒体文件
                        </div>
                      )}
                    </div>
                  </TabsContent>
                </div>
              </Tabs>
              )}
            </CardContent>
          </Card>
        </div>
      </div>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!deleting && !open) {
            setDeleteTarget(null);
          }
        }}
      >
        <AlertDialogContent
          onClick={(e) => e.stopPropagation()}
          className="w-[95vw] max-w-md p-4 md:p-6"
        >
          <AlertDialogHeader>
            <AlertDialogTitle className="text-lg md:text-xl">
              确认删除订阅
            </AlertDialogTitle>
            <AlertDialogDescription className="text-sm mt-2 break-words">
              你确定要删除{" "}
              <strong className="break-all">
                {deleteTarget?.releaseGroup}
              </strong>{" "}
              订阅吗？此操作无法撤销。
            </AlertDialogDescription>
            {waitingForWrite && (
              <p role="status" className="text-sm text-muted-foreground">
                这个订阅还有操作正在进行，操作完成后可确认删除。
              </p>
            )}
          </AlertDialogHeader>

          <div
            className="flex items-center space-x-2 py-4"
            onClick={(e) => e.stopPropagation()}
          >
            <Checkbox
              id="delete-files-option"
              checked={deleteFilesChecked}
              disabled={deleting}
              onCheckedChange={(checked) =>
                setDeleteFilesChecked(Boolean(checked))
              }
            />
            <div
              className="cursor-pointer select-none text-sm"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                if (!deleting) setDeleteFilesChecked((prev) => !prev);
              }}
            >
              同时删除已下载的文件
            </div>
          </div>

          <AlertDialogFooter className="flex-col space-y-2 sm:space-y-0 sm:flex-row">
            <AlertDialogCancel className="mt-2 sm:mt-0" disabled={deleting}>
              取消
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={(event) => {
                event.preventDefault();
                if (!deleteTarget) return;
                handleDeleteSubscription(
                  deleteTarget.subscriptionID,
                  deleteTarget.releaseGroup,
                  deleteFilesChecked
                );
              }}
              disabled={deleting || waitingForWrite}
              className="bg-destructive hover:bg-destructive/90"
            >
              {deleting && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={collectionDeleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setCollectionDeleteTarget(null);
          }
        }}
      >
        <AlertDialogContent
          onClick={(e) => e.stopPropagation()}
          className="w-[95vw] max-w-md p-4 md:p-6"
        >
          <AlertDialogHeader>
            <AlertDialogTitle className="text-lg md:text-xl">
              确认删除合集种子
            </AlertDialogTitle>
            <AlertDialogDescription className="text-sm mt-2 break-words">
              该单集属于合集种子，执行「
              {collectionDeleteTarget?.deleteSourceFile
                ? "删除源文件与媒体库文件"
                : "删除媒体库文件"}
              」会影响整个合集种子中的所有集数。确定继续吗？
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter className="flex-col space-y-2 sm:space-y-0 sm:flex-row">
            <AlertDialogCancel className="mt-2 sm:mt-0">取消</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive hover:bg-destructive/90"
              onClick={() => {
                if (!collectionDeleteTarget) return;
                const { name, hash, deleteSourceFile, subscriptionID: targetID } = collectionDeleteTarget;
                setCollectionDeleteTarget(null);
                handleDeleteFile(name, hash, deleteSourceFile, targetID);
              }}
            >
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {detailHash && (
        <TorrentFileDetailsDialog
          key={detailHash}
          hash={detailHash}
          onClose={() => setDetailHash(null)}
        />
      )}

    </>
  );
}
