import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  AlertCircle,
  ArrowRight,
  CheckCircle2,
  Loader2,
  Sparkles,
  Trash2,
} from "lucide-react";
import type {
  WashMode,
  WashRunResponse,
  WashSubscriptionTarget,
  WashTorrentTarget,
} from "@/api/config";
import { formatDate } from "@/utils/time";

export interface WashPreviewDialogProps {
  open: boolean;
  mode: WashMode | null;
  loading: boolean;
  preview: WashRunResponse | null;
  error: string | null;
  executing: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirm: () => void;
}

const MODE_COPY: Record<
  WashMode,
  { title: string; description: string }
> = {
  scheduled_group: {
    title: "完结时清理无用订阅预览",
    description:
      "同季订阅均已停止。确认后将删除下列没有入库记录的订阅及其种子和源文件。",
  },
  same_group_version: {
    title: "同订阅重复资源清理预览",
    description:
      "以下种子的全部剧集已由同一订阅中在媒体库生效的较新资源覆盖。确认后将删除列出的种子及源文件。",
  },
};

function formatSeason(season: number): string {
  return `S${String(season).padStart(2, "0")}`;
}

function formatEpisodeNumber(episode: number): string {
  return `E${String(episode).padStart(2, "0")}`;
}

function formatEpisodes(episodes: number[]): string {
  const uniqueSorted = Array.from(
    new Set(episodes.filter((ep) => Number.isFinite(ep) && ep > 0))
  ).sort((a, b) => a - b);

  if (uniqueSorted.length === 0) return "";

  const ranges: string[] = [];
  let start = uniqueSorted[0];
  let prev = uniqueSorted[0];

  for (let i = 1; i < uniqueSorted.length; i++) {
    const current = uniqueSorted[i];
    if (current === prev + 1) {
      prev = current;
      continue;
    }
    ranges.push(
      start === prev
        ? formatEpisodeNumber(start)
        : `${formatEpisodeNumber(start)}-${formatEpisodeNumber(prev)}`
    );
    start = current;
    prev = current;
  }

  ranges.push(
    start === prev
      ? formatEpisodeNumber(start)
      : `${formatEpisodeNumber(start)}-${formatEpisodeNumber(prev)}`
  );

  return ranges.join(", ");
}

function formatWashTime(value: string): string {
  if (!value || value.startsWith("0001-01-01")) return "-";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return value;
  return formatDate(value) || value;
}

function getTimeBasisLabel(timeBasis: string): string {
  return timeBasis === "rss_published_at" ? "RSS 发布时间" : "创建时间";
}

function SubscriptionTargetCard({
  target,
}: {
  target: WashSubscriptionTarget;
}) {
  const activeGroups = target.activeGroups ?? [];
  const [firstTorrent, ...remainingTorrents] = target.torrentNames ?? [];
  const groupName = target.releaseGroup || target.subscriptionID;

  return (
    <div className="rounded-2xl border border-primary/10 bg-muted/20 p-3.5 space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <span className="font-semibold text-sm text-foreground break-all">
            {target.bangumiName}
          </span>
          <Badge variant="secondary" className="rounded-lg text-xs font-mono">
            {formatSeason(target.season)}
          </Badge>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="outline" className="rounded-lg text-xs">
            {groupName} · 优先级:{target.priority}
          </Badge>
          <Badge
            variant="secondary"
            className="rounded-lg text-xs bg-destructive/10 text-destructive border-destructive/20"
          >
            含 {target.torrentCount} 个种子
          </Badge>
        </div>
      </div>

      {firstTorrent ? (
        <div className="space-y-1 text-xs text-muted-foreground">
          <div className="flex items-baseline gap-2">
            <span className="shrink-0 font-medium text-destructive">待删种子</span>
            <span className="break-all text-foreground">{firstTorrent}</span>
          </div>
          {remainingTorrents.length > 0 && (
            <details className="space-y-1">
              <summary className="cursor-pointer">
                查看其余 {remainingTorrents.length} 个种子
              </summary>
              <ul className="list-disc space-y-1 pl-4 text-foreground">
                {remainingTorrents.map((name, index) => (
                  <li key={`${index}-${name}`} className="break-all">
                    {name}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      ) : (
        <div className="text-xs text-muted-foreground break-all">
          订阅 ID {target.subscriptionID}
        </div>
      )}

      {activeGroups.length > 0 && (
        <div className="text-xs text-muted-foreground break-all">
          媒体库保留：{activeGroups.join("、")}
        </div>
      )}
    </div>
  );
}

function TorrentTargetCard({ target }: { target: WashTorrentTarget }) {
  const episodeLabel = formatEpisodes(target.episodes ?? []);
  const groupName = target.releaseGroup || target.subscriptionID;

  return (
    <div className="rounded-2xl border border-primary/10 bg-muted/20 p-3.5 space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5 min-w-0">
          <span className="font-semibold text-sm text-foreground break-all">
            {target.bangumiName}
          </span>
          <Badge variant="secondary" className="rounded-lg text-xs font-mono">
            {formatSeason(target.season)}
          </Badge>
          <Badge variant="outline" className="rounded-lg text-xs">
            {groupName}
          </Badge>
          {episodeLabel && (
            <Badge variant="secondary" className="rounded-lg text-xs font-mono">
              {episodeLabel}
            </Badge>
          )}
          {target.collection && (
            <Badge
              variant="secondary"
              className="rounded-lg text-xs bg-primary/10 text-primary border-primary/20"
            >
              合集
            </Badge>
          )}
        </div>
        <Badge variant="outline" className="rounded-lg text-[11px] font-normal">
          {getTimeBasisLabel(target.timeBasis)}
        </Badge>
      </div>

      <div className="space-y-1.5 rounded-xl bg-background/70 border border-border/60 p-2.5 text-xs">
        <div className="flex flex-col gap-1 sm:flex-row sm:items-baseline sm:justify-between">
          <div className="flex items-start gap-1.5 min-w-0">
            <span className="shrink-0 rounded bg-destructive/10 px-1.5 py-0.5 text-[11px] font-medium text-destructive">
              待删除
            </span>
            <span className="font-mono break-all text-foreground">
              {target.torrentName}
            </span>
          </div>
          <span className="shrink-0 text-muted-foreground font-mono">
            {formatWashTime(target.oldTime)}
          </span>
        </div>

        <div className="flex items-center gap-1.5 text-muted-foreground/70 pl-1">
          <ArrowRight className="h-3 w-3 shrink-0" />
          <span>已被覆盖</span>
        </div>

        <div className="flex flex-col gap-1 sm:flex-row sm:items-baseline sm:justify-between">
          <div className="flex items-start gap-1.5 min-w-0">
            <span className="shrink-0 rounded bg-emerald-500/10 px-1.5 py-0.5 text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
              保留资源
            </span>
            <span className="font-mono break-all text-foreground">
              {target.replacedByName}
            </span>
          </div>
          <span className="shrink-0 text-muted-foreground font-mono">
            {formatWashTime(target.replacedByTime)}
          </span>
        </div>
      </div>
    </div>
  );
}

export function WashPreviewDialog({
  open,
  mode,
  loading,
  preview,
  error,
  executing,
  onOpenChange,
  onConfirm,
}: WashPreviewDialogProps) {
  const copy = mode
    ? MODE_COPY[mode]
    : { title: "洗版预览", description: "" };

  const subscriptionTargets = preview?.subscriptionTargets ?? [];
  const torrentTargets = preview?.torrentTargets ?? [];
  const targetCount =
    mode === "scheduled_group"
      ? subscriptionTargets.length
      : mode === "same_group_version"
      ? torrentTargets.length
      : 0;

  const hasTargets = !loading && !error && targetCount > 0;

  const handleOpenChange = (nextOpen: boolean) => {
    if (executing) return;
    onOpenChange(nextOpen);
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="w-[calc(100vw-1.5rem)] max-w-[calc(100vw-1.5rem)] max-h-[calc(100svh-1.5rem)] overflow-hidden rounded-3xl border-primary/10 bg-background/95 p-4 backdrop-blur-md sm:w-full sm:max-w-2xl sm:p-6">
        <DialogHeader className="space-y-1">
          <DialogTitle className="text-xl font-bold anime-gradient-text flex items-center gap-2">
            <Sparkles className="h-5 w-5 text-primary" />
            {copy.title}
          </DialogTitle>
          <DialogDescription>{copy.description}</DialogDescription>
        </DialogHeader>

        {loading ? (
          <div className="flex flex-col items-center justify-center py-12 gap-3">
            <Loader2 className="h-8 w-8 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">
              正在扫描符合洗版条件的资源...
            </p>
          </div>
        ) : error ? (
          <div className="flex items-start gap-3 rounded-2xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">
            <AlertCircle className="h-5 w-5 shrink-0 mt-0.5" />
            <div className="space-y-1">
              <p className="font-medium">获取洗版预览失败</p>
              <p className="text-destructive/90 break-all">{error}</p>
            </div>
          </div>
        ) : targetCount === 0 ? (
          <div className="flex flex-col items-center justify-center py-12 gap-3 text-muted-foreground">
            <CheckCircle2 className="h-10 w-10 text-emerald-500/70" />
            <p className="text-sm font-medium text-foreground">
              当前没有符合洗版条件的资源
            </p>
          </div>
        ) : (
          <div className="space-y-3">
            <div className="flex items-center justify-between rounded-2xl border border-destructive/20 bg-destructive/5 px-4 py-2.5 text-sm">
              <span className="font-medium text-destructive">
                {mode === "scheduled_group"
                  ? `将删除 ${subscriptionTargets.length} 个订阅`
                  : `将删除 ${torrentTargets.length} 个重复种子`}
              </span>
              <span className="text-xs text-muted-foreground">
                {mode === "scheduled_group"
                  ? "确认范围以本次列出的订阅为准"
                  : "确认后仅删除本次预览锁定的条目"}
              </span>
            </div>

            <div className="max-h-[50vh] overflow-y-auto space-y-2.5 pr-1">
              {mode === "scheduled_group"
                ? subscriptionTargets.map((target) => (
                    <SubscriptionTargetCard
                      key={target.subscriptionID}
                      target={target}
                    />
                  ))
                : torrentTargets.map((target) => (
                    <TorrentTargetCard key={target.hash} target={target} />
                  ))}
            </div>
          </div>
        )}

        <DialogFooter className="gap-2 sm:gap-2">
          {hasTargets ? (
            <>
              <Button
                type="button"
                variant="outline"
                className="rounded-xl"
                onClick={() => handleOpenChange(false)}
                disabled={executing}
              >
                取消
              </Button>
              <Button
                type="button"
                variant="destructive"
                className="rounded-xl"
                onClick={onConfirm}
                disabled={executing || targetCount === 0}
              >
                {executing ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Trash2 className="h-4 w-4" />
                )}
                确认执行洗版
              </Button>
            </>
          ) : (
            <Button
              type="button"
              variant="outline"
              className="rounded-xl"
              onClick={() => handleOpenChange(false)}
              disabled={executing}
            >
              关闭
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
