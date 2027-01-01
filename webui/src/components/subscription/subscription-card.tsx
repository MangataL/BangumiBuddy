import { memo, useRef, useState } from "react";
import type { BangumiBase } from "@/api/subscription";
import { Card, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

interface SubscriptionCardProps {
  bangumi: BangumiBase;
  eager: boolean;
  expanded: boolean;
  cleanable: boolean;
  selectedSubscriptionID?: string;
  onExpand: (bangumi: BangumiBase | null) => void;
  onOpen: (bangumi: BangumiBase, subscriptionID?: string) => void;
}

const addBreakOpportunities = (str: string) => {
  // 使用零宽空格字符，允许在 & 符号处换行
  return str.replace(/&/g, "\u200B&");
};

export const SubscriptionCard = memo(function SubscriptionCard({
  bangumi,
  eager,
  expanded,
  cleanable,
  selectedSubscriptionID,
  onExpand,
  onOpen,
}: SubscriptionCardProps) {
  const posterPointerType = useRef("");
  // 首次展开时才创建各组按钮。之后保留内容，让收起时的淡出动画正常播放。
  const [menuMounted, setMenuMounted] = useState(false);
  const expand = () => {
    setMenuMounted(true);
    onExpand(bangumi);
  };
  const active = bangumi.releaseGroups.some((group) => group.active);

  return (
    <div className="relative">
      <Card
        className={cn(
          "anime-card overflow-hidden border-primary/10 cursor-pointer transition-all duration-300 [@media(hover:hover)]:hover:scale-105 motion-reduce:!transform-none motion-reduce:!transition-none w-full",
          expanded && "scale-105",
          selectedSubscriptionID && "scale-105 border-primary/30 shadow-lg"
        )}
        onClick={() => onOpen(bangumi)}
      >
        <div className="flex flex-col h-full">
          <div
            className="relative w-full h-[195px] xs:h-[240px] overflow-hidden group [content-visibility:auto]"
            onPointerDown={(event) => {
              posterPointerType.current = event.pointerType;
            }}
            onPointerEnter={(event) => {
              if (event.pointerType === "mouse") expand();
            }}
            onPointerLeave={(event) => {
              if (event.pointerType === "mouse") onExpand(null);
            }}
            onClick={(event) => {
              if (!bangumi.releaseGroups.length || expanded) return;
              if (event.detail > 0 && posterPointerType.current === "mouse") return;
              event.stopPropagation();
              expand();
            }}
          >
            <img
              loading={eager ? "eager" : "lazy"}
              decoding="async"
              src={
                bangumi.posterURL ||
                "/placeholder.svg?height=300&width=200"
              }
              alt={bangumi.bangumiName}
              style={{ width: "100%", height: "100%" }}
              className={cn(
                "object-cover absolute top-0 left-0 transition-transform duration-500 motion-reduce:transition-none",
                expanded && "motion-safe:scale-110",
                !active &&
                  "filter grayscale"
              )}
            />
            <button
              type="button"
              className="absolute inset-0 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary"
              aria-label={`${bangumi.bangumiName} 第 ${bangumi.season} 季字幕组`}
              aria-expanded={expanded}
            />
            <div
              inert={!expanded}
              className={cn(
                "absolute inset-0 bg-black/70 transition-opacity duration-300 motion-reduce:transition-none flex flex-col justify-center p-4 overflow-y-auto",
                expanded ? "opacity-100 transform-gpu" : "opacity-0"
              )}
            >
              {menuMounted && (
                <div className="space-y-2">
                  {bangumi.releaseGroups.map((group) => (
                    <button
                      key={group.subscriptionID}
                      onClick={(event) => {
                        event.stopPropagation();
                        onOpen(bangumi, group.subscriptionID);
                      }}
                      className={cn(
                        "rounded-lg px-2 py-0.5 text-xs transition-all duration-200 w-full break-words whitespace-normal",
                        selectedSubscriptionID === group.subscriptionID
                          ? group.active
                            ? "bg-primary/20 text-primary border-2 border-primary font-medium shadow-sm"
                            : "bg-white text-gray-700 border-2 border-blue-300 font-medium shadow-sm"
                          : group.active
                          ? "bg-primary/10 text-primary border border-primary/20"
                          : "bg-white text-muted-foreground border border-muted"
                      )}
                    >
                      {addBreakOpportunities(group.releaseGroup)} (
                      {group.lastAirEpisode}/{group.episodeTotalNum})
                    </button>
                  ))}
                </div>
              )}
            </div>
            <div
              className={cn(
                "pointer-events-none absolute inset-0 z-20",
                expanded && "transform-gpu"
              )}
            >
              {cleanable && (
                <div className="absolute top-2 left-2">
                  <Badge className="rounded-full bg-amber-500/90 text-white border-none px-2 py-0.5 text-xs font-medium shadow-sm">
                    可清理
                  </Badge>
                </div>
              )}

              <div className="absolute top-2 right-2">
                <Badge className="rounded-full bg-primary/80 px-2 py-1 text-xs font-bold">
                  S{bangumi.season}
                </Badge>
              </div>

              {!active && (
                <div className="absolute bottom-2 left-2">
                  <Badge
                    variant="outline"
                    className="rounded-full bg-background/70 px-2 text-xs"
                  >
                    已禁用
                  </Badge>
                </div>
              )}
            </div>
          </div>

          <CardContent className="p-2">
            <h3 className="font-semibold text-sm line-clamp-1">
              {bangumi.bangumiName}
            </h3>
            <p className="text-xs text-muted-foreground mt-0.5">
              第 {bangumi.season} 季
            </p>
          </CardContent>
        </div>
      </Card>
    </div>
  );
});
