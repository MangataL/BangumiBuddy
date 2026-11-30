import { useEffect, useState } from "react";
import { CircleAlert, Loader2 } from "lucide-react";
import subscriptionAPI, { type EpisodePreview, type TorrentFile } from "@/api/subscription";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { HybridTooltip, HybridTooltipContent, HybridTooltipTrigger } from "@/components/common/tooltip";
import { badgeVariants } from "@/components/ui/badge";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/hooks/useToast";
import { cn } from "@/lib/utils";
import { extractErrorMessage } from "@/utils/error";

function formatEpisode(season: number, episode: number) {
  return `S${String(season).padStart(2, "0")}E${String(episode).padStart(2, "0")}`;
}

export function EpisodePreviewBadge({
  preview,
  collection,
}: {
  preview: EpisodePreview;
  collection?: boolean;
}) {
  if (collection) {
    return (
      <span
        className={cn(
          badgeVariants({ variant: "outline" }),
          "whitespace-nowrap border-emerald-500/20 bg-emerald-500/10 px-1.5 py-0 text-xs text-emerald-700 dark:text-emerald-400"
        )}
      >
        合集
      </span>
    );
  }

  const { season, episode, transferredEpisode } = preview;
  const current =
    season != null && episode != null ? formatEpisode(season, episode) : null;
  const transferred = transferredEpisode
    ? formatEpisode(transferredEpisode.season, transferredEpisode.episode)
    : null;

  const episodeLabel = transferred ?? current;
  if (!episodeLabel) return null;

  const description = [
    transferred && `已入库 ${transferred}`,
    current !== transferred && (current ? `当前预览 ${current}` : "当前集数未识别"),
  ].filter(Boolean).join("，");

  return (
    <TooltipProvider>
      <HybridTooltip>
        <HybridTooltipTrigger
          aria-label={description}
          className={cn(
            badgeVariants({ variant: "outline" }),
            "gap-1 whitespace-nowrap border-emerald-500/20 bg-emerald-500/10 px-1.5 py-0 font-mono text-xs text-emerald-700 dark:text-emerald-400"
          )}
        >
          {episodeLabel}
          {transferred && current && transferred !== current && (
            <>
              <span aria-hidden="true" className="text-muted-foreground">→</span>
              <span className="text-foreground">{current}</span>
            </>
          )}
        </HybridTooltipTrigger>
        <HybridTooltipContent side="top" className="w-auto px-3 py-1.5 text-xs">
          {description}
        </HybridTooltipContent>
      </HybridTooltip>
    </TooltipProvider>
  );
}

export function TorrentFileDetailsDialog({
  hash,
  onClose,
}: {
  hash: string;
  onClose: () => void;
}) {
  const [files, setFiles] = useState<TorrentFile[]>([]);
  const [detailsLoading, setDetailsLoading] = useState(true);
  const [detailsError, setDetailsError] = useState<string | null>(null);
  const { toast } = useToast();

  useEffect(() => {
    const request = new AbortController();
    const fetchFiles = async () => {
      try {
        setFiles(await subscriptionAPI.getTorrentFiles(hash, request.signal));
      } catch (error) {
        if (request.signal.aborted) return;
        const description = extractErrorMessage(error, "无法获取文件信息");
        setDetailsError(description);
        toast({ title: "获取文件信息失败", description, variant: "destructive" });
      } finally {
        if (!request.signal.aborted) setDetailsLoading(false);
      }
    };
    fetchFiles();
    return () => request.abort();
  }, [hash, toast]);

  return (
    <Dialog open onOpenChange={onClose}>
      <DialogContent aria-describedby={undefined} className="w-[95dvw] sm:max-w-[700px] max-h-[80dvh] grid-cols-1 overflow-y-auto p-4 md:p-6 scrollbar-hide rounded-xl">
        <DialogHeader>
          <DialogTitle className="text-lg md:text-xl">文件转移详情</DialogTitle>
        </DialogHeader>

        {detailsLoading ? (
          <div className="flex justify-center items-center py-12">
            <Loader2 className="h-8 w-8 animate-spin text-primary" />
          </div>
        ) : detailsError ? (
          <Alert variant="destructive">
            <CircleAlert className="h-4 w-4" />
            <AlertTitle>获取文件信息失败</AlertTitle>
            <AlertDescription>{detailsError}</AlertDescription>
          </Alert>
        ) : files.length === 0 ? (
          <div className="text-sm text-muted-foreground p-4 text-center">
            无文件信息
          </div>
        ) : (
          <div className="space-y-3">
            {files.map((file) => (
              <Card
                key={file.fileName}
                className={cn(
                  "anime-card",
                  file.linkName
                    ? "border-green-500/30 bg-gradient-to-r from-green-500/5 to-transparent"
                    : "border-gray-500/30 bg-gradient-to-r from-gray-500/5 to-transparent"
                )}
              >
                <CardContent className="space-y-3 p-3 md:p-4">
                  <EpisodePreviewBadge preview={file} />
                  <dl className="grid grid-cols-1 gap-3 text-xs md:grid-cols-2 md:gap-4">
                    <div className="space-y-1.5">
                      <dt className="font-medium text-muted-foreground">原始文件</dt>
                      <dd className="break-all rounded-lg bg-muted/50 px-3 py-2 font-mono md:text-sm">
                        {file.fileName}
                      </dd>
                    </div>
                    <div className="space-y-1.5">
                      <dt className="font-medium text-muted-foreground">媒体库文件</dt>
                      <dd className={cn(
                        "break-all rounded-lg px-3 py-2",
                        file.linkName
                          ? "bg-primary/10 font-mono text-primary md:text-sm"
                          : "bg-muted/50 text-muted-foreground"
                      )}>
                        {file.linkName || "未转移或已被覆盖"}
                      </dd>
                    </div>
                  </dl>
                </CardContent>
              </Card>
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
