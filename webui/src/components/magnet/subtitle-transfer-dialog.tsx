import { useState, useEffect, useMemo, useRef } from "react";
import axios from "axios";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import {
  FolderOpen,
  FileText,
  ArrowRight,
  Loader2,
  MapPin,
  Info,
  ChevronDown,
  ChevronLeft,
  CheckCircle2,
  AlertCircle,
  AlertTriangle,
  Video,
  Settings,
  Subtitles,
  Upload,
} from "lucide-react";
import magnetAPI, {
  type TorrentFile,
  type DownloadType,
  type AddSubtitlesResult,
  type MagnetTransferResult,
} from "@/api/magnet";
import { configAPI } from "@/api/config";
import { cn } from "@/lib/utils";
import { useToast } from "@/hooks/useToast";
import { useMobile } from "@/hooks/useMobile";
import { TorrentDirectoryTree } from "./torrent-directory-tree";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  SourceDirectorySelector,
  type SourceSelection,
} from "./source-directory-selector";
import { LocalSubtitleUploader } from "./local-subtitle-uploader";
import { extractErrorMessage } from "@/utils/error";
import { EpisodePositionInput } from "@/components/subscription/episode-position-input";
import {
  HybridTooltip,
  HybridTooltipContent,
  HybridTooltipTrigger,
} from "@/components/common/tooltip";
import { TooltipProvider } from "@/components/ui/tooltip";
import { ScrollArea } from "@/components/ui/scroll-area";

interface SubtitleTransferDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  taskID: string;
  torrentFiles: TorrentFile[];
  savedDownloadedFiles?: string[];
  downloadType: DownloadType;
  transferableNames?: Set<string>;
  transferDisabled?: boolean;
  isDownloading?: boolean;
  transferHint?: string;
  onTransfer?: (fileNames: string[]) => Promise<MagnetTransferResult>;
  onSuccess?: () => void;
}

type ViewState = "selection" | "preview";
type SourceMode = "upload" | "server";
type TransferPhase = "idle" | "writing" | "syncing";

interface PreviewSnapshot {
  mode: SourceMode;
  files: File[];
}

export function detectSingleMediaDirectory(files: TorrentFile[]): string | null {
  const dirs = new Set<string>();
  for (const file of files) {
    if (!file.download || !file.media) continue;
    const slash = file.fileName.lastIndexOf("/");
    dirs.add(slash >= 0 ? file.fileName.slice(0, slash) : "");
  }
  return dirs.size === 1 ? [...dirs][0] : null;
}

function targetConflictKey(res: AddSubtitlesResult): string {
  return res.targetRelPath || res.targetPath || "";
}

function formatWriteFailureDetails(entries: [string, string][]): string {
  return entries
    .map(([k, v]) => `${k.split("/").pop()}: ${v}`)
    .join("；");
}

function classifyMediaSyncPaths(
  mediaPaths: string[],
  opts: {
    canSyncLibrary: boolean;
    transferableNames?: Set<string>;
    savedDownloadedSet: Set<string>;
    isDownloading: boolean;
  }
) {
  const ready: string[] = [];
  const downloading: string[] = [];
  const unselected: string[] = [];
  const unavailable: string[] = [];
  const seen = new Set<string>();
  for (const mediaPath of mediaPaths) {
    if (!mediaPath || seen.has(mediaPath)) continue;
    seen.add(mediaPath);
    if (opts.canSyncLibrary && opts.transferableNames?.has(mediaPath)) {
      ready.push(mediaPath);
      continue;
    }
    if (!opts.savedDownloadedSet.has(mediaPath)) {
      unselected.push(mediaPath);
    } else if (opts.isDownloading) {
      downloading.push(mediaPath);
    } else {
      unavailable.push(mediaPath);
    }
  }
  return { ready, downloading, unselected, unavailable };
}

export function SubtitleTransferDialog({
  open,
  onOpenChange,
  taskID,
  torrentFiles,
  savedDownloadedFiles,
  downloadType,
  transferableNames,
  transferDisabled = false,
  isDownloading = false,
  transferHint,
  onTransfer,
  onSuccess,
}: SubtitleTransferDialogProps) {
  const { toast } = useToast();
  const isMobile = useMobile();
  const [view, setView] = useState<ViewState>("selection");
  const [sourceMode, setSourceMode] = useState<SourceMode>("upload");
  const [initialPath, setInitialPath] = useState<string>("/");
  const [transferPhase, setTransferPhase] = useState<TransferPhase>("idle");
  const [loadingPreview, setLoadingPreview] = useState(false);

  // 选择状态（本地上传与服务器目录互不干扰）
  const [uploadedFiles, setUploadedFiles] = useState<File[]>([]);
  const [selectedSource, setSelectedSource] = useState<SourceSelection | null>(
    null
  );
  const [selectedTargetDir, setSelectedTargetDir] = useState<string | null>(
    null
  );
  const [preserveOriginal, setPreserveOriginal] = useState(true);
  const [syncToLibrary, setSyncToLibrary] = useState(true);

  // 预览状态与会话快照
  const [previewItems, setPreviewItems] = useState<
    Record<string, AddSubtitlesResult>
  >({});
  const [previewSnapshot, setPreviewSnapshot] =
    useState<PreviewSnapshot | null>(null);
  const [confirmedFiles, setConfirmedFiles] = useState<Record<string, boolean>>(
    {}
  );

  const [episodeLocation, setEpisodeLocation] = useState<string>("");
  const [episodeOffset, setEpisodeOffset] = useState<string>("");
  const [season, setSeason] = useState<string>("");
  const [extensionLevel, setExtensionLevel] = useState<string>("");
  const [episodeToolsExpanded, setEpisodeToolsExpanded] = useState(!isMobile);

  // 会话版本号：来源/选择变更或关闭弹窗时自增，确保过期异步预览响应绝不覆盖新状态
  const previewSeqRef = useRef(0);
  const invalidatePendingPreview = () => {
    previewSeqRef.current += 1;
    setLoadingPreview(false);
  };

  const transferring = transferPhase !== "idle";

  const downloadedTorrentFiles = useMemo(
    () => torrentFiles.filter((file) => file.download),
    [torrentFiles]
  );

  const defaultSingleDir = useMemo(
    () => detectSingleMediaDirectory(torrentFiles),
    [torrentFiles]
  );

  const canSyncLibrary = useMemo(
    () => !transferDisabled && (transferableNames?.size ?? 0) > 0,
    [transferDisabled, transferableNames]
  );

  // 已持久化的下载勾选集合（不受详情页未保存草稿污染）
  const savedDownloadedSet = useMemo(() => {
    if (savedDownloadedFiles !== undefined) {
      return new Set(savedDownloadedFiles);
    }
    return new Set(
      torrentFiles.filter((f) => f.download).map((f) => f.fileName)
    );
  }, [savedDownloadedFiles, torrentFiles]);

  // 预览确认页中，基于当前已勾选（或可勾选）关联视频精确推导禁用原因，不向未选下载的视频承诺自动入库
  const syncDisabledReason = useMemo(() => {
    const confirmedMedia = Object.entries(previewItems)
      .filter(([key, res]) => confirmedFiles[key] && !res.error && res.mediaFilePath)
      .map(([, res]) => res.mediaFilePath!);
    const previewMedia =
      confirmedMedia.length > 0
        ? confirmedMedia
        : Object.values(previewItems)
            .filter((res) => !res.error && res.mediaFilePath)
            .map((res) => res.mediaFilePath!);
    if (previewMedia.length > 0) {
      const classified = classifyMediaSyncPaths(previewMedia, {
        canSyncLibrary,
        transferableNames,
        savedDownloadedSet,
        isDownloading,
      });
      if (classified.downloading.length > 0 && classified.unselected.length > 0) {
        return "已选下载的视频完成后将自动入库，未选中下载的视频不会自动入库";
      }
      if (classified.downloading.length > 0) {
        return "视频下载完成后将随任务自动入库";
      }
      if (classified.unselected.length > 0 && classified.unavailable.length === 0) {
        return "关联视频未选中下载（不会自动入库）";
      }
    }
    return isDownloading
      ? "视频下载完成后将随任务自动入库"
      : transferHint || "当前暂无可入库的已下载视频";
  }, [
    previewItems,
    confirmedFiles,
    canSyncLibrary,
    transferableNames,
    savedDownloadedSet,
    isDownloading,
    transferHint,
  ]);

  // 统计目标路径冲突：映射至相同目标路径的多个源字幕
  const targetGroups = useMemo(() => {
    const groups = new Map<string, string[]>();
    Object.entries(previewItems).forEach(([key, res]) => {
      if (res.error) return;
      const targetKey = targetConflictKey(res);
      if (!targetKey) return;
      const list = groups.get(targetKey) ?? [];
      list.push(key);
      groups.set(targetKey, list);
    });
    return groups;
  }, [previewItems]);

  const conflictingKeys = useMemo(() => {
    const keys = new Set<string>();
    targetGroups.forEach((sources) => {
      if (sources.length > 1) {
        sources.forEach((s) => keys.add(s));
      }
    });
    return keys;
  }, [targetGroups]);

  const selectablePreviewEntries = useMemo(
    () => Object.entries(previewItems).filter(([, res]) => !res.error),
    [previewItems]
  );
  const selectablePreviewCount = selectablePreviewEntries.length;

  const hasConflictInConfirmed = useMemo(() => {
    const chosenTargets = new Set<string>();
    for (const [key, res] of Object.entries(previewItems)) {
      if (!confirmedFiles[key] || res.error) continue;
      const targetKey = targetConflictKey(res);
      if (!targetKey) continue;
      if (chosenTargets.has(targetKey)) return true;
      chosenTargets.add(targetKey);
    }
    return false;
  }, [previewItems, confirmedFiles]);

  // 弹窗打开/关闭时重置会话态，与配置异步加载完全解耦
  useEffect(() => {
    previewSeqRef.current += 1;
    setLoadingPreview(false);
    setTransferPhase("idle");
    setUploadedFiles([]);
    setPreviewItems({});
    setPreviewSnapshot(null);
    setConfirmedFiles({});
    if (open) {
      setView("selection");
      setSourceMode("upload");
      setSelectedSource(null);
      setSelectedTargetDir(defaultSingleDir);
      setSyncToLibrary(canSyncLibrary);
      setEpisodeLocation("");
      setEpisodeOffset("");
      setSeason("");
      setExtensionLevel("");
      setEpisodeToolsExpanded(!isMobile);
    }
  }, [open, taskID]);

  // 独立加载服务器目录默认路径（带取消标记，不干扰表单初始化）
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    const loadDefaultPath = async () => {
      try {
        const config = await configAPI.getDownloadManagerConfig();
        if (cancelled) return;
        const defaultPath =
          downloadType === "tv" ? config.tvSavePath : config.movieSavePath;
        setInitialPath(defaultPath || "/");
      } catch (error) {
        if (cancelled) return;
        console.error("Failed to load default path:", error);
        setInitialPath("/");
      }
    };
    loadDefaultPath();
    return () => {
      cancelled = true;
    };
  }, [open, downloadType]);

  const activeMode = previewSnapshot?.mode ?? sourceMode;
  const hasSelectedSource =
    sourceMode === "upload" ? uploadedFiles.length > 0 : !!selectedSource?.path;

  const handleSourceModeChange = (nextMode: SourceMode) => {
    if (nextMode === sourceMode) return;
    invalidatePendingPreview();
    setSourceMode(nextMode);
  };

  const handleUploadedFilesChange = (files: File[]) => {
    invalidatePendingPreview();
    setUploadedFiles(files);
  };

  const handleServerSourceChange = (source: SourceSelection | null) => {
    invalidatePendingPreview();
    setSelectedSource(source);
  };

  const handleTargetDirChange = (target: string | null) => {
    invalidatePendingPreview();
    setSelectedTargetDir(target);
  };

  // 切换单条勾选；同一目标路径冲突组内自动互斥单选
  const toggleConfirmedFile = (key: string, checked: boolean) => {
    setConfirmedFiles((prev) => {
      const next = { ...prev, [key]: checked };
      if (checked && previewItems[key]) {
        const targetKey = targetConflictKey(previewItems[key]);
        const siblings = targetGroups.get(targetKey);
        if (siblings && siblings.length > 1) {
          siblings.forEach((other) => {
            if (other !== key) next[other] = false;
          });
        }
      }
      return next;
    });
  };

  // 生成预览
  const handleGeneratePreview = async () => {
    if (!hasSelectedSource) {
      toast({
        title: "请选择源字幕",
        description:
          sourceMode === "upload"
            ? "请先添加至少一个本地字幕文件"
            : "请选择服务器目录或具体字幕文件",
        variant: "destructive",
      });
      return;
    }

    if (selectedTargetDir === null) {
      toast({
        title: "请选择目标",
        description: "请选择转移的目标位置",
        variant: "destructive",
      });
      return;
    }

    const extensionLevelTrimmed = extensionLevel.trim();
    const extensionLevelValue =
      extensionLevelTrimmed === "" ? undefined : Number(extensionLevelTrimmed);
    if (
      sourceMode === "upload" &&
      extensionLevelValue !== undefined &&
      (!Number.isInteger(extensionLevelValue) || extensionLevelValue < 1)
    ) {
      toast({
        title: "扩展层级无效",
        description: "本地上传模式下扩展层级至少为 1（或留空以保留全部后缀）",
        variant: "destructive",
      });
      return;
    }

    const seq = ++previewSeqRef.current;
    const capturedMode = sourceMode;
    const capturedFiles = [...uploadedFiles];
    const capturedSource = selectedSource;

    setLoadingPreview(true);
    try {
      const offsetValue =
        episodeOffset.trim() === "" ? undefined : Number(episodeOffset);
      const seasonValue = season.trim() === "" ? undefined : Number(season);

      const resp = await magnetAPI.previewAddSubtitles(taskID, {
        ...(capturedMode === "upload"
          ? { subtitleFileNames: capturedFiles.map((f) => f.name) }
          : { subtitlePath: capturedSource!.path }),
        dstPath: selectedTargetDir,
        episodeLocation: episodeLocation || undefined,
        episodeOffset: offsetValue,
        season: seasonValue,
        extensionLevel: extensionLevelValue,
      });

      // 若请求期间用户切换了来源、修改了清单或关闭了弹窗，直接丢弃过期响应
      if (seq !== previewSeqRef.current) return;

      let filteredResults = resp.subtitleFiles;
      if (capturedMode === "server" && capturedSource?.type === "file") {
        filteredResults = Object.fromEntries(
          Object.entries(resp.subtitleFiles).filter(
            ([path]) => path === capturedSource.path
          )
        );
      }

      const counts = new Map<string, number>();
      Object.values(filteredResults).forEach((res) => {
        if (res.error) return;
        const tk = targetConflictKey(res);
        if (tk) counts.set(tk, (counts.get(tk) ?? 0) + 1);
      });

      const initialConfirmed: Record<string, boolean> = {};
      Object.entries(filteredResults).forEach(([key, res]) => {
        const tk = targetConflictKey(res);
        initialConfirmed[key] = !res.error && (counts.get(tk) ?? 0) <= 1;
      });

      setPreviewItems(filteredResults);
      setPreviewSnapshot({ mode: capturedMode, files: capturedFiles });
      setConfirmedFiles(initialConfirmed);
      setSyncToLibrary(canSyncLibrary);
      setView("preview");
    } catch (error) {
      if (seq !== previewSeqRef.current) return;
      toast({
        title: "生成预览失败",
        description: extractErrorMessage(error),
        variant: "destructive",
      });
    } finally {
      if (seq === previewSeqRef.current) {
        setLoadingPreview(false);
      }
    }
  };

  // 两阶段执行：阶段 A 写入下载目录 -> 阶段 B 按需同步媒体库
  const handleTransfer = async () => {
    const selectedEntries = Object.entries(previewItems).filter(
      ([key, res]) => confirmedFiles[key] && !res.error && res.targetPath
    );

    if (selectedEntries.length === 0) {
      toast({
        title: "未选择文件",
        description: "请至少勾选一个有效的转移项",
        variant: "destructive",
      });
      return;
    }

    if (hasConflictInConfirmed) {
      toast({
        title: "存在目标文件名冲突",
        description: "同一目标路径只能勾选一个源字幕，请调整勾选项",
        variant: "destructive",
      });
      return;
    }

    const mode = previewSnapshot?.mode ?? sourceMode;
    const snapshotFiles = previewSnapshot?.files ?? uploadedFiles;

    setTransferPhase("writing");
    try {
      let writeResp;
      if (mode === "upload") {
        const fileMap = new Map(snapshotFiles.map((f) => [f.name, f]));
        const items: { file: File; targetRelPath: string }[] = [];
        for (const [key, res] of selectedEntries) {
          const file = fileMap.get(key);
          if (!file || !res.targetRelPath) {
            toast({
              title: "上传项失效",
              description: `请返回重新选择字幕文件：${key}`,
              variant: "destructive",
            });
            return;
          }
          items.push({ file, targetRelPath: res.targetRelPath });
        }
        writeResp = await magnetAPI.uploadSubtitles(taskID, items);
      } else {
        const filesToTransfer: Record<string, string> = {};
        selectedEntries.forEach(([path, res]) => {
          if (res.targetPath) {
            filesToTransfer[path] = res.targetPath;
          }
        });
        writeResp = await magnetAPI.addSubtitles(taskID, {
          subtitleFiles: filesToTransfer,
          preserveOriginal,
        });
      }

      const failedWriteEntries = Object.entries(writeResp.failedDetails ?? {});
      const succeededSet = new Set(
        writeResp.succeededSources ??
          selectedEntries
            .map(([key]) => key)
            .filter(
              (key) => !(writeResp.failedDetails && key in writeResp.failedDetails)
            )
      );

      if (writeResp.successCount === 0) {
        toast({
          title: "字幕写入失败",
          description:
            formatWriteFailureDetails(failedWriteEntries) ||
            "未能写入任何字幕文件",
          variant: "destructive",
        });
        return;
      }

      // 精确分类可同步与跳过原因：以已保存的下载选择为准，区分未选中下载、正在下载中（自动入库）、任务暂不可入库
      const succeededMediaPaths = selectedEntries
        .filter(([key, res]) => succeededSet.has(key) && !!res.mediaFilePath)
        .map(([, res]) => res.mediaFilePath!);
      const {
        ready: mediaToSync,
        downloading: downloadingSkipped,
        unselected: unselectedSkipped,
        unavailable: unavailableSkipped,
      } = classifyMediaSyncPaths(succeededMediaPaths, {
        canSyncLibrary,
        transferableNames,
        savedDownloadedSet,
        isDownloading,
      });

      const formatSkippedSummary = (): string[] => {
        const notes: string[] = [];
        const baseNames = (list: string[]) =>
          list.map((p) => p.split("/").pop() || p).join("、");
        if (downloadingSkipped.length > 0) {
          notes.push(
            `正在下载中（完成后将随任务自动入库）：${baseNames(downloadingSkipped)}`
          );
        }
        if (unselectedSkipped.length > 0) {
          notes.push(
            `未选中下载（不会自动入库）：${baseNames(unselectedSkipped)}`
          );
        }
        if (unavailableSkipped.length > 0) {
          notes.push(
            `当前暂不可入库已跳过（${transferHint || "任务状态或清单未就绪"}）：${baseNames(unavailableSkipped)}`
          );
        }
        return notes;
      };

      const parts: string[] = [`已写入下载目录 ${writeResp.successCount} 个字幕`];
      let hasError = failedWriteEntries.length > 0;
      if (failedWriteEntries.length > 0) {
        parts.push(
          `写入失败 ${failedWriteEntries.length} 个（${formatWriteFailureDetails(failedWriteEntries)}）`
        );
      }

      let title = "字幕写入完成";
      const userOptedOutSync = canSyncLibrary && !syncToLibrary;

      if (!userOptedOutSync && mediaToSync.length > 0) {
        setTransferPhase("syncing");
        try {
          const transferResult = onTransfer
            ? await onTransfer(mediaToSync)
            : await magnetAPI.transferFiles(taskID, mediaToSync);

          if (transferResult.succeeded.length > 0) {
            parts.push(`媒体库同步成功 ${transferResult.succeeded.length} 个视频`);
          }
          if (transferResult.failed.length > 0) {
            hasError = true;
            const failDetail = transferResult.failed
              .map((f) => `${f.fileName.split("/").pop()}: ${f.message}`)
              .join("；");
            parts.push(
              `媒体库同步失败 ${transferResult.failed.length} 个（${failDetail}），下载目录字幕已保留`
            );
          }
          parts.push(...formatSkippedSummary());
          if (transferResult.warning) {
            parts.push(transferResult.warning);
          }

          title = hasError
            ? "字幕已写入，部分操作未完成"
            : "字幕转移并同步入库完成";
        } catch (syncError) {
          hasError = true;
          const isTimeout =
            axios.isAxiosError(syncError) &&
            (syncError.code === "ECONNABORTED" ||
              syncError.response?.status === 504);
          parts.push(
            isTimeout
              ? "同步媒体库耗时较长，后台可能仍在处理，请稍后刷新查看"
              : `同步媒体库失败：${extractErrorMessage(syncError)}`
          );
          parts.push(...formatSkippedSummary());
          title = "字幕已写入下载目录，媒体库同步未完成";
        }
      } else {
        if (!userOptedOutSync) {
          parts.push(...formatSkippedSummary());
        }
        if (hasError) {
          title = "字幕部分写入失败";
        }
      }

      toast({
        title,
        description: parts.join("；"),
        variant: hasError ? "destructive" : "default",
      });

      onSuccess?.();
      onOpenChange(false);
    } catch (error) {
      const isPayloadTooLarge =
        axios.isAxiosError(error) && error.response?.status === 413;
      toast({
        title: "转移失败",
        description: isPayloadTooLarge
          ? "超出服务器上传体积限制，请分批上传"
          : extractErrorMessage(error),
        variant: "destructive",
      });
    } finally {
      setTransferPhase("idle");
    }
  };

  const renderSourceSelector = () => (
    <div className="flex-1 min-h-0 flex flex-col gap-3">
      <div className="grid grid-cols-2 gap-1 p-1 rounded-xl bg-muted/50 border">
        <button
          type="button"
          onClick={() => handleSourceModeChange("upload")}
          className={cn(
            "flex items-center justify-center gap-1.5 py-1.5 px-3 rounded-lg text-xs font-medium transition-all",
            sourceMode === "upload"
              ? "bg-background text-foreground shadow-sm"
              : "text-muted-foreground hover:text-foreground"
          )}
        >
          <Upload className="w-3.5 h-3.5" />
          本地上传
          {uploadedFiles.length > 0 && (
            <span className="ml-0.5 px-1.5 py-0.2 rounded-full bg-primary/15 text-primary text-[10px]">
              {uploadedFiles.length}
            </span>
          )}
        </button>
        <button
          type="button"
          onClick={() => handleSourceModeChange("server")}
          className={cn(
            "flex items-center justify-center gap-1.5 py-1.5 px-3 rounded-lg text-xs font-medium transition-all",
            sourceMode === "server"
              ? "bg-background text-foreground shadow-sm"
              : "text-muted-foreground hover:text-foreground"
          )}
        >
          <FolderOpen className="w-3.5 h-3.5" />
          服务器目录
        </button>
      </div>

      {sourceMode === "upload" ? (
        <LocalSubtitleUploader
          files={uploadedFiles}
          onChange={handleUploadedFilesChange}
          className="flex-1 min-h-0"
        />
      ) : (
        <SourceDirectorySelector
          initialPath={initialPath}
          selectedSource={selectedSource}
          onSelectSource={handleServerSourceChange}
          isMobile={isMobile}
          className="flex-1 min-h-0"
        />
      )}
    </div>
  );

  const renderTargetSelector = () => (
    <div className="flex-1 min-h-0 flex flex-col">
      <TorrentDirectoryTree
        files={downloadedTorrentFiles}
        selectedPath={selectedTargetDir}
        onSelect={handleTargetDirChange}
        className="flex-1"
      />
      {selectedTargetDir !== null && (
        <div className="mt-3 p-3 rounded-xl bg-purple-500/5 border border-purple-500/10">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2 min-w-0">
              {downloadedTorrentFiles.find(
                (f) => f.fileName === selectedTargetDir
              )?.media ? (
                <Video className="w-4 h-4 text-purple-600 flex-shrink-0" />
              ) : (
                <FolderOpen className="w-4 h-4 text-purple-600 flex-shrink-0" />
              )}
              <span className="text-xs font-medium text-purple-700 dark:text-purple-300 truncate">
                已选目标: {selectedTargetDir || "根目录"}
              </span>
            </div>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => handleTargetDirChange(null)}
              className="h-6 px-2 text-[10px] hover:bg-purple-500/10 text-purple-600 flex-shrink-0"
            >
              重置
            </Button>
          </div>
        </div>
      )}
    </div>
  );

  const renderSelection = () => (
    <div className="flex-1 min-h-0 overflow-hidden py-4">
      {isMobile ? (
        <Tabs defaultValue="source" className="h-full flex flex-col min-h-0">
          <TabsList className="grid w-full grid-cols-2 rounded-xl">
            <TabsTrigger value="source" className="rounded-lg">
              源字幕
            </TabsTrigger>
            <TabsTrigger value="target" className="rounded-lg">
              目标位置
            </TabsTrigger>
          </TabsList>
          <TabsContent
            value="source"
            className="flex-1 min-h-0 mt-4 flex-col data-[state=active]:flex data-[state=inactive]:hidden"
          >
            {renderSourceSelector()}
          </TabsContent>
          <TabsContent
            value="target"
            className="flex-1 min-h-0 mt-4 overflow-hidden flex flex-col gap-3 data-[state=active]:flex data-[state=inactive]:hidden"
          >
            <Label className="text-sm font-medium">
              选择目标（目录或媒体文件）
            </Label>
            {renderTargetSelector()}
          </TabsContent>
        </Tabs>
      ) : (
        <div className="grid grid-cols-2 gap-6 h-full min-h-0">
          <div className="flex flex-col h-full min-h-0">
            <Label className="text-sm font-semibold mb-3 flex items-center gap-2">
              <Subtitles className="w-4 h-4 text-primary" />
              1. 选择源字幕
            </Label>
            {renderSourceSelector()}
          </div>
          <div className="flex flex-col h-full min-h-0">
            <Label className="text-sm font-semibold mb-3 flex items-center gap-2">
              <Video className="w-4 h-4 text-purple-500" />
              2. 选择目标位置（目录或媒体文件）
            </Label>
            {renderTargetSelector()}
          </div>
        </div>
      )}
    </div>
  );

  const getFileStem = (name: string): string => {
    const lastDot = name.lastIndexOf(".");
    return lastDot > 0 ? name.slice(0, lastDot) : name;
  };

  const renderPreview = () => {
    const nonConflictSelectable = selectablePreviewEntries.filter(
      ([key]) => !conflictingKeys.has(key)
    );
    const allNonConflictSelected =
      nonConflictSelectable.length > 0 &&
      nonConflictSelectable.every(([key]) => confirmedFiles[key]);

    return (
      <div className="flex-1 min-h-0 flex flex-col py-4 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 mb-4 px-1">
          <div className="flex items-center gap-2">
            <div className="p-1.5 rounded-lg bg-green-500/10">
              <CheckCircle2 className="w-4 h-4 text-primary" />
            </div>
            <h3 className="font-semibold">转移预览与确认</h3>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <div className="flex items-center gap-2 px-2 py-1 rounded-lg hover:bg-muted/50 transition-colors">
              <Checkbox
                id="sync-to-library"
                checked={canSyncLibrary && syncToLibrary}
                disabled={!canSyncLibrary || transferring}
                onCheckedChange={(checked) => setSyncToLibrary(!!checked)}
              />
              <Label
                htmlFor="sync-to-library"
                className={cn(
                  "text-xs font-medium select-none",
                  canSyncLibrary
                    ? "cursor-pointer"
                    : "text-muted-foreground cursor-not-allowed"
                )}
              >
                同时同步到媒体库
              </Label>
              {!canSyncLibrary && (
                <span className="text-[11px] text-muted-foreground">
                  （{syncDisabledReason}）
                </span>
              )}
            </div>

            {activeMode === "server" && (
              <div className="flex items-center gap-2 px-2 py-1 rounded-lg hover:bg-muted/50 transition-colors">
                <Checkbox
                  id="preserve-original"
                  checked={preserveOriginal}
                  disabled={transferring}
                  onCheckedChange={(checked) => setPreserveOriginal(!!checked)}
                />
                <Label
                  htmlFor="preserve-original"
                  className="text-xs font-medium cursor-pointer select-none"
                >
                  保留原字幕
                </Label>
              </div>
            )}

            <div className="flex items-center gap-2 px-2 py-1 rounded-lg hover:bg-muted/50 transition-colors">
              <Checkbox
                id="select-all"
                disabled={nonConflictSelectable.length === 0 || transferring}
                checked={allNonConflictSelected}
                onCheckedChange={(checked) => {
                  const next: Record<string, boolean> = { ...confirmedFiles };
                  nonConflictSelectable.forEach(([path]) => {
                    next[path] = !!checked;
                  });
                  setConfirmedFiles(next);
                }}
              />
              <Label
                htmlFor="select-all"
                className="text-xs font-medium cursor-pointer select-none"
              >
                全选
              </Label>
            </div>
            <span className="text-[10px] font-bold uppercase tracking-wider text-muted-foreground bg-muted/50 px-2 py-1 rounded-md">
              {selectablePreviewCount} 个项目
            </span>
          </div>
        </div>

        {selectablePreviewCount === 0 && (
          <div className="mb-3 flex items-center gap-2 px-3 py-2.5 rounded-xl bg-amber-500/10 border border-amber-500/20 text-xs text-amber-800 dark:text-amber-300">
            <AlertTriangle className="w-4 h-4 flex-shrink-0" />
            <span>
              当前没有可转移的有效匹配项，请点击「返回修改」检查字幕识别修正参数或目标目录。
            </span>
          </div>
        )}

        <ScrollArea className="flex-1 border rounded-2xl bg-muted/5">
          <div className="p-4 space-y-4">
            {Object.entries(previewItems).map(([path, res]) => {
              const isConflict = conflictingKeys.has(path);
              return (
                <div
                  key={path}
                  className={cn(
                    "group relative flex items-start gap-4 p-4 rounded-xl border transition-all duration-200",
                    res.error || isConflict
                      ? "bg-red-500/5 border-red-500/25 shadow-sm"
                      : confirmedFiles[path]
                        ? "bg-white dark:bg-zinc-900 border-blue-500/30 shadow-sm"
                        : "bg-white dark:bg-zinc-900 border-zinc-200 dark:border-zinc-800 opacity-70 shadow-none"
                  )}
                >
                  <div className="flex flex-col items-center gap-3">
                    <Checkbox
                      id={path}
                      checked={!!confirmedFiles[path]}
                      onCheckedChange={(checked) =>
                        toggleConfirmedFile(path, !!checked)
                      }
                      disabled={!!res.error || transferring}
                      className="mt-1"
                    />
                  </div>

                  <div className="flex-1 min-w-0 flex flex-col gap-4">
                    <div className="grid grid-cols-1 lg:grid-cols-[1fr_auto_1fr] items-start gap-4">
                      {/* Source */}
                      <div className="space-y-1.5">
                        <div className="flex items-center gap-1.5 text-muted-foreground">
                          <Subtitles className="w-3.5 h-3.5" />
                          <span className="text-[10px] font-bold uppercase tracking-wider opacity-70">
                            源文件
                          </span>
                        </div>
                        <div
                          className="text-sm font-medium leading-relaxed break-all"
                          title={path}
                        >
                          {path.split("/").pop()}
                        </div>
                      </div>

                      {/* Desktop Arrow */}
                      <div className="hidden lg:flex flex-col items-center self-stretch py-2">
                        <div className="h-full w-[1px] bg-gradient-to-b from-transparent via-zinc-200 dark:via-zinc-800 to-transparent flex items-center justify-center">
                          <ArrowRight className="w-4 h-4 text-muted-foreground bg-white dark:bg-zinc-900 rounded-full p-0.5 border" />
                        </div>
                      </div>

                      {/* Mobile Divider */}
                      <div className="lg:hidden flex items-center gap-2 py-1">
                        <div className="h-[1px] flex-1 bg-zinc-100 dark:bg-zinc-800" />
                        <ArrowRight className="w-3.5 h-3.5 text-muted-foreground opacity-50" />
                        <div className="h-[1px] flex-1 bg-zinc-100 dark:bg-zinc-800" />
                      </div>

                      {/* Target */}
                      <div className="space-y-1.5">
                        <div className="flex items-center justify-between gap-2">
                          <div
                            className={cn(
                              "flex items-center gap-1.5",
                              res.error ? "text-red-500" : "text-blue-600"
                            )}
                          >
                            <Subtitles className="w-3.5 h-3.5" />
                            <span className="text-[10px] font-bold uppercase tracking-wider opacity-70">
                              重命名后
                            </span>
                          </div>
                          {!res.error && res.targetExists && (
                            <span className="inline-flex items-center gap-1 text-[11px] font-medium px-2 py-0.5 rounded-md bg-amber-500/15 text-amber-700 dark:text-amber-300">
                              <AlertTriangle className="w-3 h-3" />
                              将覆盖已有字幕
                            </span>
                          )}
                        </div>
                        <div
                          className={cn(
                            "text-sm font-bold leading-relaxed break-all",
                            res.error
                              ? "text-red-500"
                              : "text-zinc-700 dark:text-zinc-200"
                          )}
                          title={res.newFileName || "无法匹配"}
                        >
                          {!res.error && res.newFileName
                            ? (() => {
                                const mediaBase = res.mediaFileName
                                  ? getFileStem(res.mediaFileName)
                                  : "";
                                if (
                                  mediaBase &&
                                  res.newFileName.startsWith(mediaBase)
                                ) {
                                  return (
                                    <>
                                      <span className="text-blue-600 dark:text-blue-400">
                                        {mediaBase}
                                      </span>
                                      <span className="text-zinc-400 dark:text-zinc-500 font-normal">
                                        {res.newFileName.slice(mediaBase.length)}
                                      </span>
                                    </>
                                  );
                                }
                                return res.newFileName;
                              })()
                            : "无法匹配"}
                        </div>
                      </div>
                    </div>

                    {/* Additional Info */}
                    {(res.targetPath || res.error || isConflict) && (
                      <div className="pt-3 border-t border-zinc-100 dark:border-zinc-800/50 space-y-2">
                        {res.targetPath && (
                          <div className="flex items-start gap-2 text-[11px] text-muted-foreground bg-muted/30 p-2.5 rounded-lg border border-zinc-100 dark:border-zinc-800/50">
                            <MapPin className="w-3.5 h-3.5 mt-0.5 flex-shrink-0" />
                            <span className="break-all font-mono">
                              {res.targetPath}
                            </span>
                          </div>
                        )}
                        {isConflict && !res.error && (
                          <div className="flex items-start gap-2 text-[11px] text-red-500 font-semibold bg-red-500/10 p-2.5 rounded-lg border border-red-500/10">
                            <AlertCircle className="w-3.5 h-3.5 mt-0.5 flex-shrink-0" />
                            <span>
                              多个字幕重命名后目标路径冲突，同一目标仅可勾选一个（可调整扩展层级区分后缀）
                            </span>
                          </div>
                        )}
                        {res.error && (
                          <div className="flex items-start gap-2 text-[11px] text-red-500 font-semibold bg-red-500/10 p-2.5 rounded-lg border border-red-500/10">
                            <AlertCircle className="w-3.5 h-3.5 mt-0.5 flex-shrink-0" />
                            <span className="break-words">{res.error}</span>
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </ScrollArea>
      </div>
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => !transferring && onOpenChange(next)}
    >
      <DialogContent
        className={cn(
          "flex flex-col rounded-2xl min-h-0",
          isMobile
            ? "w-[95vw] max-w-[95vw] h-[85vh] p-4"
            : "w-[80vw] max-w-5xl h-[80vh] p-6"
        )}
        onOpenAutoFocus={(event) => event.preventDefault()}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-xl">
            <div className="p-2 rounded-xl bg-blue-500/10">
              <FileText
                className={
                  isMobile ? "w-4 h-4 text-primary" : "w-5 h-5 text-primary"
                }
              />
            </div>
            <span className="anime-gradient-text">字幕转移助手</span>
          </DialogTitle>
          <DialogDescription>
            {view === "selection"
              ? "上传本地字幕或从服务器目录选择，并指定目标媒体位置"
              : "确认最终的转移映射关系"}
          </DialogDescription>
        </DialogHeader>

        {view === "selection" ? renderSelection() : renderPreview()}

        {/* 字幕识别修正工具栏 */}
        {view === "selection" && downloadType === "tv" && (
          <div className="py-2 border-t mt-auto">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setEpisodeToolsExpanded(!episodeToolsExpanded)}
              className="w-full justify-between h-9 text-xs text-blue-600 hover:bg-blue-500/5 rounded-xl transition-all"
            >
              <div className="flex items-center gap-2">
                <Settings className="w-3.5 h-3.5" />
                字幕识别修正
              </div>
              <ChevronDown
                className={cn(
                  "w-4 h-4 transition-transform duration-300",
                  episodeToolsExpanded && "rotate-180"
                )}
              />
            </Button>

            {episodeToolsExpanded && (
              <div className="grid grid-cols-2 md:grid-cols-4 gap-4 pt-3 pb-1 animate-in fade-in slide-in-from-top-2 duration-300">
                <EpisodePositionInput
                  value={episodeLocation}
                  onChange={(val) => {
                    invalidatePendingPreview();
                    setEpisodeLocation(val);
                  }}
                  className="space-y-1.5"
                  showTooltipButton={false}
                  labelContainerClassName="gap-1.5 ml-1"
                  labelClassName="text-[11px] font-medium text-muted-foreground"
                  inputClassName="h-9 rounded-xl text-sm bg-muted/20 border-none focus-visible:ring-blue-500/30"
                />

                <div className="space-y-1.5">
                  <div className="flex items-center gap-1.5 ml-1">
                    <Label className="text-[11px] font-medium text-muted-foreground">
                      集数偏移
                    </Label>
                    <TooltipProvider>
                      <HybridTooltip>
                        <HybridTooltipTrigger>
                          <Info className="h-3 w-3 text-muted-foreground/60 hover:text-blue-500 transition-colors" />
                        </HybridTooltipTrigger>
                        <HybridTooltipContent>
                          正数推迟，负数提前
                        </HybridTooltipContent>
                      </HybridTooltip>
                    </TooltipProvider>
                  </div>
                  <Input
                    type="number"
                    value={episodeOffset}
                    onChange={(e) => {
                      invalidatePendingPreview();
                      setEpisodeOffset(e.target.value);
                    }}
                    placeholder="0"
                    className="h-9 rounded-xl text-sm bg-muted/20 border-none focus-visible:ring-blue-500/30"
                  />
                </div>

                <div className="space-y-1.5">
                  <div className="flex items-center gap-1.5 ml-1">
                    <Label className="text-[11px] font-medium text-muted-foreground">
                      匹配季数
                    </Label>
                    <TooltipProvider>
                      <HybridTooltip>
                        <HybridTooltipTrigger>
                          <Info className="h-3 w-3 text-muted-foreground/60 hover:text-blue-500 transition-colors" />
                        </HybridTooltipTrigger>
                        <HybridTooltipContent>
                          指定字幕文件所属的季度信息，留空则自动识别
                        </HybridTooltipContent>
                      </HybridTooltip>
                    </TooltipProvider>
                  </div>
                  <Input
                    type="number"
                    value={season}
                    onChange={(e) => {
                      invalidatePendingPreview();
                      setSeason(e.target.value);
                    }}
                    placeholder="自动"
                    className="h-9 rounded-xl text-sm bg-muted/20 border-none focus-visible:ring-blue-500/30"
                  />
                </div>

                <div className="space-y-1.5">
                  <div className="flex items-center gap-1.5 ml-1">
                    <Label className="text-[11px] font-medium text-muted-foreground">
                      扩展层级
                    </Label>
                    <TooltipProvider>
                      <HybridTooltip>
                        <HybridTooltipTrigger>
                          <Info className="h-3 w-3 text-muted-foreground/60 hover:text-blue-500 transition-colors" />
                        </HybridTooltipTrigger>
                        <HybridTooltipContent>
                          字幕文件多级后缀保留层级 (如: 设置为2时，a.b.c.ass
                          -&gt; .c.ass)，本地上传最小为 1，留空全保留
                        </HybridTooltipContent>
                      </HybridTooltip>
                    </TooltipProvider>
                  </div>
                  <Input
                    type="number"
                    min={sourceMode === "upload" ? 1 : undefined}
                    value={extensionLevel}
                    onChange={(e) => {
                      invalidatePendingPreview();
                      setExtensionLevel(e.target.value);
                    }}
                    placeholder="自动"
                    className="h-9 rounded-xl text-sm bg-muted/20 border-none focus-visible:ring-blue-500/30"
                  />
                </div>
              </div>
            )}
          </div>
        )}

        <DialogFooter className="gap-2 sm:gap-0">
          {view === "selection" ? (
            <>
              <Button
                variant="ghost"
                onClick={() => onOpenChange(false)}
                className="rounded-xl"
              >
                取消
              </Button>
              <Button
                onClick={handleGeneratePreview}
                disabled={
                  !hasSelectedSource ||
                  selectedTargetDir === null ||
                  loadingPreview
                }
                className="rounded-xl bg-gradient-to-r from-primary to-blue-500 anime-button"
              >
                {loadingPreview ? (
                  <Loader2 className="w-4 h-4 mr-2 animate-spin" />
                ) : (
                  <ArrowRight className="w-4 h-4 mr-2" />
                )}
                生成预览
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="outline"
                disabled={transferring}
                onClick={() => setView("selection")}
                className="rounded-xl"
              >
                <ChevronLeft className="w-4 h-4" />
                返回修改
              </Button>
              <Button
                onClick={handleTransfer}
                disabled={
                  transferring ||
                  hasConflictInConfirmed ||
                  Object.values(confirmedFiles).every((v) => !v)
                }
                className="rounded-xl bg-gradient-to-r from-primary to-blue-500 anime-button"
              >
                {transferring ? (
                  <Loader2 className="w-4 h-4 mr-2 animate-spin" />
                ) : (
                  <CheckCircle2 className="w-4 h-4 mr-2" />
                )}
                {transferPhase === "writing"
                  ? "正在写入字幕..."
                  : transferPhase === "syncing"
                    ? "正在同步媒体库..."
                    : "确认转移"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
