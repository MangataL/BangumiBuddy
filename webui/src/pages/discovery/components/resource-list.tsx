import { Download } from "lucide-react";

import type { ResourceCandidate } from "@/api/discovery";
import { cn } from "@/lib/utils";

import { formatDate } from "../discovery-options";

export function ResourceList({
  resources,
  isMovie = false,
  groupName,
  onAddResource,
}: {
  resources: ResourceCandidate[];
  isMovie?: boolean;
  groupName?: string;
  onAddResource: (resource: ResourceCandidate) => void;
}) {
  const inGroup = !!groupName;
  if (resources.length === 0) {
    return (
      <p className="rounded-xl border border-dashed border-border/80 bg-muted/35 px-4 py-8 text-center text-sm text-muted-foreground">
        暂无可用资源
      </p>
    );
  }

  return (
    <div className="space-y-2">
      {resources.map((resource) => (
        <div
          key={`${resource.title}-${resource.magnetLink}`}
          className={cn(
            "flex gap-3 rounded-xl border border-border/60 bg-background/70 px-3.5 py-3 transition-[background-color,border-color] duration-150 [@media(hover:hover)]:hover:border-border [@media(hover:hover)]:hover:bg-muted/35",
            inGroup ? "items-center" : "flex-col sm:flex-row sm:items-center"
          )}
        >
          <div className="min-w-0 flex-1">
            <p className="break-words text-[13.5px] font-medium leading-relaxed text-foreground">
              {resource.title}
            </p>
            <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums text-muted-foreground">
              {resource.releaseGroup &&
                (!inGroup ||
                  (resource.releaseGroup !== groupName &&
                    !resource.title.includes(resource.releaseGroup))) && (
                  <span className="rounded-md bg-primary/10 px-1.5 py-0.5 font-medium text-sky-700 dark:bg-primary/15 dark:text-sky-300">
                    {resource.releaseGroup}
                  </span>
                )}
              {resource.size && (
                <span className="rounded-md bg-muted/80 px-1.5 py-0.5 font-medium text-foreground/80">
                  {resource.size}
                </span>
              )}
              {resource.publishedAt && (
                <span className="px-0.5">{formatDate(resource.publishedAt)}</span>
              )}
              <span className="rounded-md border border-border/60 px-1.5 py-0.5">
                {isMovie || resource.suggestedDownloadType === "movie"
                  ? "剧场版"
                  : "番剧"}
              </span>
            </div>
          </div>
          <button
            type="button"
            className={cn(
              "inline-flex shrink-0 items-center justify-center gap-1.5 border border-border/80 bg-card text-muted-foreground shadow-[0_1px_2px_rgba(15,23,42,0.04)] transition-[color,background-color,border-color,transform] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary active:scale-95 motion-reduce:transform-none sm:self-center [@media(hover:hover)]:hover:border-primary/50 [@media(hover:hover)]:hover:bg-primary/10 [@media(hover:hover)]:hover:text-sky-700 dark:[@media(hover:hover)]:hover:text-sky-300",
              inGroup
                ? "size-9 rounded-xl"
                : "h-9 rounded-xl px-3 text-xs font-semibold text-foreground"
            )}
            title="下载"
            aria-label={`下载资源 ${resource.title}`}
            onClick={() =>
              onAddResource(
                isMovie
                  ? { ...resource, suggestedDownloadType: "movie" }
                  : resource
              )
            }
          >
            <Download className="h-4 w-4" />
            {!inGroup && "下载"}
          </button>
        </div>
      ))}
    </div>
  );
}
