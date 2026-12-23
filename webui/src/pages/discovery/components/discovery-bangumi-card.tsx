import type { ReactNode } from "react";

import type { BangumiCandidate } from "@/api/discovery";
import { cn } from "@/lib/utils";

import { PosterImage } from "./poster-image";

interface DiscoveryBangumiCardProps {
  item: BangumiCandidate;
  muted?: boolean;
  badge?: ReactNode;
  meta?: ReactNode;
  children?: ReactNode;
  onOpenDetail: (item: BangumiCandidate, showOverview?: boolean) => void;
}

export function DiscoveryBangumiCard({
  item,
  muted = false,
  badge,
  meta,
  children,
  onOpenDetail,
}: DiscoveryBangumiCardProps) {
  return (
    <article className="discovery-poster group relative isolate flex min-w-0 flex-col">
      <div className="relative">
        <button
          type="button"
          className={cn(
            "discovery-poster__frame relative block w-full overflow-hidden rounded-2xl bg-muted/40 text-left",
            "ring-1 ring-inset ring-black/[0.07] dark:ring-white/[0.08]",
            "shadow-[0_2px_10px_-3px_rgba(15,23,42,0.12)] transition-[transform,box-shadow] duration-200 ease-out",
            "[@media(hover:hover)]:group-hover:shadow-[0_14px_28px_-12px_rgba(15,23,42,0.28)]",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-background",
            "active:scale-[0.98] active:duration-100",
            "motion-reduce:transform-none motion-reduce:transition-none"
          )}
          onClick={() => onOpenDetail(item, true)}
          aria-label={`查看 ${item.name} 详情`}
          aria-haspopup="dialog"
        >
          <PosterImage
            src={item.posterURL}
            alt=""
            muted={muted}
            className="rounded-none"
            imageClassName="discovery-poster__image"
          />

          <div
            aria-hidden
            className="pointer-events-none absolute inset-0 rounded-2xl ring-1 ring-inset ring-black/[0.06] dark:ring-white/[0.08]"
          />

          {badge}
        </button>

        {children}
      </div>

      <div className="mt-2 px-0.5">
        <h3
          title={item.name}
          onClick={() => onOpenDetail(item, true)}
          className={cn(
            "line-clamp-2 cursor-pointer text-[13px] font-semibold leading-[1.35] tracking-tight transition-colors duration-150 sm:text-[13.5px]",
            muted
              ? "text-muted-foreground"
              : "text-foreground [@media(hover:hover)]:group-hover:text-sky-700 dark:[@media(hover:hover)]:group-hover:text-sky-300"
          )}
        >
          {item.name}
        </h3>
        {meta}
      </div>
    </article>
  );
}
