import { useEffect, useState } from "react";
import { ListTodo } from "lucide-react";
import { Switch } from "@/components/ui/switch";
import { Button } from "@/components/ui/button";
import { CronInput } from "@/components/common/cron-input";
import { SettingLabel } from "@/components/common/setting-label";
import type { ScraperConfig } from "@/api/config";
import { ScraperTaskListDialog } from "./scraper-task-list-dialog";

export interface ScraperConfigSectionProps {
  scraperConfig: ScraperConfig;
  focusCheckCron: boolean;
  checkCronError: string;
  onUpdateScraperConfig: <K extends keyof ScraperConfig>(
    field: K,
    value: ScraperConfig[K]
  ) => void;
}

export function ScraperConfigSection({
  scraperConfig,
  focusCheckCron,
  checkCronError,
  onUpdateScraperConfig,
}: ScraperConfigSectionProps) {
  const [taskDialogOpen, setTaskDialogOpen] = useState(false);

  useEffect(() => {
    if (focusCheckCron && scraperConfig.enable) {
      document.getElementById("scraper-check-cron")?.focus();
    }
  }, [focusCheckCron, scraperConfig.enable]);

  return (
    <div className="space-y-4 border-t border-primary/10 pt-5">
      <h3 className="text-lg font-semibold">媒体库元数据补全</h3>

      <div className="space-y-3 pl-4 border-l-2 border-primary/10">
        <div className="flex flex-wrap items-center gap-3">
          <SettingLabel
            htmlFor="scraper-enable"
            label="缺失元数据补全"
            description="只对开启后新入库的订阅剧集生效。按设定时间检查媒体库刮削生成的 NFO 文件，标题、剧情简介或图片与 TMDB 不一致时更新，全部补全后不再检查"
          />
          <div className="flex items-center gap-3">
            <Switch
              id="scraper-enable"
              checked={scraperConfig.enable}
              onCheckedChange={(checked) =>
                onUpdateScraperConfig("enable", checked)
              }
            />
            {scraperConfig.enable && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="h-7 gap-1 rounded-lg px-2.5 text-xs"
                onClick={() => setTaskDialogOpen(true)}
              >
                <ListTodo className="h-3 w-3" />
                待补全任务
              </Button>
            )}
          </div>
        </div>

        {scraperConfig.enable && (
          <div className="pl-4 border-l-2 border-primary/10">
            <CronInput
              id="scraper-check-cron"
              label="检查时间"
              value={scraperConfig.checkCron}
              error={checkCronError}
              onChange={(nextValue) =>
                onUpdateScraperConfig("checkCron", nextValue)
              }
            />
          </div>
        )}
      </div>

      <ScraperTaskListDialog
        open={taskDialogOpen}
        onOpenChange={setTaskDialogOpen}
      />
    </div>
  );
}
