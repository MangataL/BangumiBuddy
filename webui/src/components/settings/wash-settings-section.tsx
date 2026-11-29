import { useRef, useState } from "react";
import { Info, Play } from "lucide-react";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Button } from "@/components/ui/button";
import { TooltipProvider } from "@/components/ui/tooltip";
import { CronInput } from "@/components/common/cron-input";
import {
  HybridTooltip,
  HybridTooltipContent,
  HybridTooltipTrigger,
} from "@/components/common/tooltip";
import {
  configAPI,
  type WashConfig,
  type WashMode,
  type WashRunRequest,
  type WashRunResponse,
} from "@/api/config";
import { useToast } from "@/hooks/useToast";
import { extractErrorMessage } from "@/utils/error";
import { validateScheduledWashCron } from "@/utils/cron";
import { WashPreviewDialog } from "./wash-preview-dialog";

export { validateScheduledWashCron };

export interface WashSettingsSectionProps {
  washConfig: WashConfig;
  scheduledWashCronError: string;
  onUpdateWashConfig: <K extends keyof WashConfig>(
    field: K,
    value: WashConfig[K]
  ) => void;
}

function WashSettingLabel({
  htmlFor,
  label,
  description,
}: {
  htmlFor: string;
  label: string;
  description: string;
}) {
  return (
    <div className="flex items-center gap-1.5 sm:w-48 shrink-0">
      <Label htmlFor={htmlFor} className="text-sm font-medium">
        {label}
      </Label>
      <TooltipProvider>
        <HybridTooltip>
          <HybridTooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="h-5 w-5 shrink-0 rounded-full"
              aria-label={`${label}说明`}
            >
              <Info className="h-3.5 w-3.5 text-muted-foreground" />
            </Button>
          </HybridTooltipTrigger>
          <HybridTooltipContent className="max-w-xs">
            <p>{description}</p>
          </HybridTooltipContent>
        </HybridTooltip>
      </TooltipProvider>
    </div>
  );
}

export function WashSettingsSection({
  washConfig,
  scheduledWashCronError,
  onUpdateWashConfig,
}: WashSettingsSectionProps) {
  const { toast } = useToast();
  const requestIDRef = useRef(0);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [activeMode, setActiveMode] = useState<WashMode | null>(null);
  const [loadingPreview, setLoadingPreview] = useState(false);
  const [preview, setPreview] = useState<WashRunResponse | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [executing, setExecuting] = useState(false);

  const handleOpenManualWash = async (mode: WashMode) => {
    const requestID = ++requestIDRef.current;
    setActiveMode(mode);
    setDialogOpen(true);
    setLoadingPreview(true);
    setPreview(null);
    setPreviewError(null);

    try {
      const response = await configAPI.washBangumis({
        mode,
        dryRun: true,
      });
      if (requestIDRef.current !== requestID) return;
      setPreview(response);
    } catch (error) {
      if (requestIDRef.current !== requestID) return;
      setPreviewError(extractErrorMessage(error, "获取洗版预览失败"));
    } finally {
      if (requestIDRef.current === requestID) {
        setLoadingPreview(false);
      }
    }
  };

  const handleDialogOpenChange = (nextOpen: boolean) => {
    if (executing) return;
    if (!nextOpen) {
      requestIDRef.current += 1;
      setLoadingPreview(false);
    }
    setDialogOpen(nextOpen);
  };

  const handleConfirmWash = async () => {
    if (!activeMode || !preview || executing) return;

    let req: WashRunRequest;
    if (activeMode === "scheduled_group") {
      const targetSubscriptionIDs = (preview.subscriptionTargets ?? []).map(
        (item) => item.subscriptionID
      );
      if (targetSubscriptionIDs.length === 0) return;
      req = {
        mode: "scheduled_group",
        dryRun: false,
        targetSubscriptionIDs,
      };
    } else {
      const targetHashes = (preview.torrentTargets ?? []).map(
        (item) => item.hash
      );
      if (targetHashes.length === 0) return;
      req = {
        mode: "same_group_version",
        dryRun: false,
        targetHashes,
      };
    }

    setExecuting(true);
    try {
      const result = await configAPI.washBangumis(req);
      const failures = result.failures ?? [];
      const summaryParts: string[] = [];

      if (activeMode === "scheduled_group") {
        summaryParts.push(
          result.deletedTorrents > 0
            ? `已删除 ${result.deletedSubscriptions} 个订阅（含 ${result.deletedTorrents} 个种子）`
            : `已删除 ${result.deletedSubscriptions} 个订阅`
        );
      } else {
        summaryParts.push(`已删除 ${result.deletedTorrents} 个重复种子`);
      }

      if (result.skippedCount > 0) {
        summaryParts.push(`跳过 ${result.skippedCount} 项`);
      }

      if (failures.length > 0) {
        const failureSummary = failures
          .map((item) => `${item.name}（${item.error}）`)
          .join("；");
        toast({
          title: "洗版执行存在失败",
          description: `${summaryParts.join("，")}；失败 ${failures.length} 项：${failureSummary}`,
          variant: "destructive",
        });
      } else {
        toast({
          title: "洗版完成",
          description: summaryParts.join("，"),
        });
      }

      setDialogOpen(false);
    } catch (error) {
      toast({
        title: "执行洗版失败",
        description: extractErrorMessage(error),
        variant: "destructive",
      });
    } finally {
      setExecuting(false);
    }
  };

  return (
    <div className="space-y-4 border-t border-primary/10 pt-5">
      <h3 className="text-lg font-semibold">自动洗版</h3>

      <div className="space-y-4 pl-4 border-l-2 border-primary/10">
        <div className="flex flex-wrap items-center gap-3">
          <WashSettingLabel
            htmlFor="wash-priority-episode"
            label="单集优先级清理"
            description="高优先级单集入库时会删除低优先级种子与文件"
          />
          <Switch
            id="wash-priority-episode"
            checked={washConfig.enablePriorityEpisodeWash}
            onCheckedChange={(checked) =>
              onUpdateWashConfig("enablePriorityEpisodeWash", checked)
            }
          />
        </div>

        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-3">
            <WashSettingLabel
              htmlFor="wash-scheduled-group"
              label="完结时清理无用订阅"
              description="同季所有订阅均已停止时，清理掉所有单集都不在媒体库中的订阅，建议同时开启「自动停止订阅」"
            />
            <div className="flex items-center gap-3">
              <Switch
                id="wash-scheduled-group"
                checked={washConfig.enableScheduledGroupWash}
                onCheckedChange={(checked) =>
                  onUpdateWashConfig("enableScheduledGroupWash", checked)
                }
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="h-7 gap-1 rounded-lg px-2.5 text-xs"
                aria-label="执行完结时清理无用订阅"
                onClick={() => handleOpenManualWash("scheduled_group")}
                disabled={loadingPreview || executing}
              >
                <Play className="h-3 w-3" />
                执行
              </Button>
            </div>
          </div>

          {washConfig.enableScheduledGroupWash && (
            <div className="pl-4 border-l-2 border-primary/10">
              <CronInput
                id="wash-scheduled-cron"
                label="定时规则"
                value={washConfig.scheduledWashCron}
                error={scheduledWashCronError}
                onChange={(nextValue) =>
                  onUpdateWashConfig("scheduledWashCron", nextValue)
                }
              />
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <WashSettingLabel
            htmlFor="wash-same-group-version"
            label="同订阅重复资源清理"
            description="同一个订阅中的同一集只保留最后发布的一个版本（不区分简中繁中等语言）"
          />
          <div className="flex items-center gap-3">
            <Switch
              id="wash-same-group-version"
              checked={washConfig.enableSameGroupVersionWash}
              onCheckedChange={(checked) =>
                onUpdateWashConfig("enableSameGroupVersionWash", checked)
              }
            />
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 gap-1 rounded-lg px-2.5 text-xs"
              aria-label="执行同订阅重复资源清理"
              onClick={() => handleOpenManualWash("same_group_version")}
              disabled={loadingPreview || executing}
            >
              <Play className="h-3 w-3" />
              执行
            </Button>
          </div>
        </div>
      </div>

      <WashPreviewDialog
        open={dialogOpen}
        mode={activeMode}
        loading={loadingPreview}
        preview={preview}
        error={previewError}
        executing={executing}
        onOpenChange={handleDialogOpenChange}
        onConfirm={handleConfirmWash}
      />
    </div>
  );
}
