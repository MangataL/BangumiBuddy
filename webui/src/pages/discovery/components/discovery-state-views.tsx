import { useEffect, useState } from "react";
import { AlertCircle, Compass, RefreshCw } from "lucide-react";

import {
  getAlternativeSource,
  sourceLabels,
  type DiscoverySource,
} from "@/api/discovery";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

import { discoveryPosterGridClassName } from "../poster-grid";

export function SourceAlternative({
  source,
  waiting,
  searchByName = false,
  onSwitch,
}: {
  source: DiscoverySource;
  waiting: boolean;
  searchByName?: boolean;
  onSwitch: (next: DiscoverySource) => void;
}) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!waiting) return;
    const timer = setTimeout(() => setSlow(true), 4000);
    return () => clearTimeout(timer);
  }, [waiting]);
  if (waiting && !slow) return null;
  const next = getAlternativeSource(source);
  return (
    <div
      role="status"
      className={cn(
        "flex flex-none flex-wrap items-center justify-center gap-x-3 gap-y-2 rounded-xl px-3 py-2 text-xs text-muted-foreground",
        waiting && "border border-border/60 bg-card/80 backdrop-blur-sm"
      )}
    >
      {waiting && <span>{sourceLabels[source]}响应较慢</span>}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="h-8 rounded-lg text-xs"
        onClick={() => onSwitch(next)}
      >
        {searchByName
          ? `在 ${sourceLabels[next]} 搜索同名番剧`
          : `切换到 ${sourceLabels[next]}`}
      </Button>
    </div>
  );
}

export function PosterGridSkeleton({ count = 10 }: { count?: number }) {
  return (
    <div className={discoveryPosterGridClassName} aria-label="正在加载放送表">
      {Array.from({ length: count }, (_, index) => (
        <div key={index} className="space-y-2">
          <Skeleton className="aspect-[2/3] w-full rounded-2xl motion-reduce:animate-none" />
          <Skeleton className="h-3.5 w-4/5 rounded-md motion-reduce:animate-none" />
        </div>
      ))}
    </div>
  );
}

export function EmptyDiscoveryState({
  title,
  description,
}: {
  title: string;
  description: string;
}) {
  return (
    <div className="flex min-h-64 flex-col items-center justify-center px-6 text-center">
      <div className="mb-3.5 flex h-11 w-11 items-center justify-center rounded-2xl border border-border/60 bg-card/80 text-primary shadow-sm">
        <Compass className="h-5 w-5" />
      </div>
      <h3 className="text-sm font-semibold text-foreground">{title}</h3>
      <p className="mt-1 max-w-sm text-xs leading-5 text-muted-foreground">
        {description}
      </p>
    </div>
  );
}

export function DiscoveryErrorState({
  title = "暂时无法加载",
  description,
  onRetry,
}: {
  title?: string;
  description: string;
  onRetry: () => void;
}) {
  return (
    <div className="flex min-h-64 flex-col items-center justify-center px-6 text-center">
      <div className="mb-3.5 flex h-11 w-11 items-center justify-center rounded-2xl border border-destructive/20 bg-destructive/10 text-destructive">
        <AlertCircle className="h-5 w-5" />
      </div>
      <h3 className="text-sm font-semibold text-foreground">{title}</h3>
      <p className="mt-1 max-w-md text-xs leading-5 text-muted-foreground">
        {description}
      </p>
      <Button
        variant="outline"
        size="sm"
        className="mt-4 h-8 rounded-xl px-3.5 text-xs"
        onClick={onRetry}
      >
        <RefreshCw className="h-3.5 w-3.5" />
        重试
      </Button>
    </div>
  );
}
