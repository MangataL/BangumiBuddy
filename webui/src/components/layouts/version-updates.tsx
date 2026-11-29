import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { CalendarClock, History } from "lucide-react";
import { type ReleaseNotes, type UpgradeStatus, upgradeAPI, upgradeQuery } from "@/api/upgrade";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { describeCronExpression } from "@/utils/cron";
import { extractErrorMessage } from "@/utils/error";
import { useToast } from "@/hooks/useToast";

function versionSummary({ previousVersion, currentVersion }: UpgradeStatus) {
  return previousVersion
    ? `上次运行 ${previousVersion}，当前运行 ${currentVersion}。`
    : `当前运行 ${currentVersion}。上次运行的版本未知。`;
}

const changeGroups = [
  { field: "features", title: "新的功能" },
  { field: "fixes", title: "缺陷修复" },
  { field: "breakingChanges", title: "破坏性变更" },
] as const;

function UpdateDetails({ actions, releases, onNavigate }: {
  actions: UpgradeStatus["pendingActions"];
  releases: ReleaseNotes[];
  onNavigate: () => void;
}) {
  if (releases.length === 0 && actions.length === 0) {
    return <p className="text-sm text-muted-foreground">当前版本暂无更新说明。</p>;
  }

  return (
    <div className="space-y-5">
      {changeGroups.map(({ field, title }) => {
        const entries = releases.flatMap((release) => {
          const changes = release[field];
          return changes?.length ? [{ release, changes }] : [];
        });
        const showActions = field === "breakingChanges" && actions.length > 0;
        if (entries.length === 0 && !showActions) return null;

        return (
          <section key={field} className="space-y-3">
            <h3 className="font-semibold">{title}</h3>
            {showActions && (
              <div className="space-y-2 rounded-xl border border-primary/20 bg-primary/5 p-4">
                <h4 className="font-medium">待处理事项</h4>
                {actions.map((action) => (
                  <div key={action.kind} className="space-y-2">
                    <h5 className="flex items-center gap-2 text-sm font-medium">
                      <CalendarClock className="h-4 w-4 text-primary" />
                      确认元数据补全检查时间
                    </h5>
                    <p className="text-sm text-muted-foreground">
                      升级前每 {action.previousIntervalHours} 小时检查一次，当前{describeCronExpression(action.checkCron)}。
                      请在元数据设置中保存要使用的检查时间。
                    </p>
                    <Button asChild size="sm" variant="outline">
                      <Link to="/settings?tab=metadata#scraper-check-cron" onClick={onNavigate}>
                        设置检查时间
                      </Link>
                    </Button>
                  </div>
                ))}
              </div>
            )}
            {entries.map(({ release, changes }) => (
              <div key={release.version} className="space-y-1.5">
                <h4 className="flex items-center gap-2 text-sm font-medium">
                  {release.version}
                  {release.unread && <span className="text-xs text-primary">未读</span>}
                </h4>
                <ul className="list-disc space-y-1 pl-5 text-sm leading-relaxed text-muted-foreground">
                  {changes.map((change) => <li key={change}>{change}</li>)}
                </ul>
              </div>
            ))}
          </section>
        );
      })}
    </div>
  );
}

function AcknowledgeButton({ version, onRead }: { version: string; onRead?: () => void }) {
  const client = useQueryClient();
  const { toast } = useToast();
  const mutation = useMutation({
    mutationFn: upgradeAPI.acknowledge,
    onSuccess: () => {
      onRead?.();
      return client.invalidateQueries({ queryKey: upgradeQuery.queryKey });
    },
    onError: (error) => toast({
      title: "标记已读失败",
      description: extractErrorMessage(error),
      variant: "destructive",
    }),
  });
  return (
    <Button disabled={mutation.isPending} onClick={() => mutation.mutate(version)}>
      标记为已读
    </Button>
  );
}

type DialogMode = { kind: "manual" } | { kind: "automatic"; version: string };

export function UpgradeDialog() {
  const { data, isError, refetch } = useQuery(upgradeQuery);
  const [mode, setMode] = useState<DialogMode | null>(null);
  const navigatingToSettings = useRef(false);
  useEffect(() => {
    if (!data?.releases.some((release) => release.unread)) return;
    const key = `upgrade-dialog-shown:${data.currentVersion}`;
    if (sessionStorage.getItem(key)) return;
    sessionStorage.setItem(key, "1");
    setMode((current) =>
      current?.kind === "manual"
        ? current
        : { kind: "automatic", version: data.currentVersion }
    );
  }, [data]);

  const unread = data?.releases.filter((release) => release.unread) ?? [];
  const latestUnread = unread[0];
  const manual = mode?.kind === "manual";
  const open = manual || (
    mode?.kind === "automatic" && mode.version === data?.currentVersion && !!latestUnread
  );
  const close = () => setMode(null);
  const closeAutomatic = () => {
    setMode((current) => current?.kind === "automatic" ? null : current);
  };
  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) {
          setMode({ kind: "manual" });
          void refetch();
        } else {
          close();
        }
      }}
    >
      <DialogTrigger asChild>
        <Button variant="ghost" size="icon" className="mr-2 rounded-full" aria-label="版本与更新">
          <History aria-hidden="true" className="h-5 w-5" />
        </Button>
      </DialogTrigger>
      <DialogContent
        className="max-h-[85dvh] w-[calc(100%-2rem)] max-w-xl grid-rows-[auto_minmax(0,1fr)_auto] rounded-xl"
        onCloseAutoFocus={(event) => {
          if (navigatingToSettings.current) {
            event.preventDefault();
            navigatingToSettings.current = false;
            document.getElementById("scraper-check-cron")?.focus();
          }
        }}
      >
        <DialogHeader>
          <DialogTitle>版本更新</DialogTitle>
          <DialogDescription>
            {data ? versionSummary(data) : isError ? "更新说明加载失败。" : "正在加载更新说明…"}
          </DialogDescription>
        </DialogHeader>
        <div className="overflow-y-auto">
          {data && (
            <UpdateDetails
              actions={data.pendingActions}
              releases={manual ? data.releases : unread}
              onNavigate={() => {
                navigatingToSettings.current = true;
                close();
              }}
            />
          )}
          {isError && (
            <Button size="sm" variant="outline" onClick={() => void refetch()}>
              重试
            </Button>
          )}
        </div>
        <DialogFooter className="gap-2">
          <Button variant="outline" onClick={close}>{manual ? "关闭" : "稍后再看"}</Button>
          {latestUnread && (
            <AcknowledgeButton
              version={latestUnread.version}
              onRead={manual ? undefined : closeAutomatic}
            />
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
