import { useState } from "react";
import { ArrowLeft, ChevronLeft, ChevronRight, Loader2 } from "lucide-react";

import type {
  BangumiCandidate,
  ResourceCandidate,
  SearchDiscoveryResp,
} from "@/api/discovery";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

import { discoveryPosterGridClassName } from "../poster-grid";
import { getSearchPageCount } from "../search-pagination";
import { BangumiPosterCard, type OpenDetail } from "./bangumi-poster-card";
import {
  DiscoveryErrorState,
  EmptyDiscoveryState,
  PosterGridSkeleton,
} from "./discovery-state-views";
import { ResourceList } from "./resource-list";

interface DiscoverySearchWorkspaceProps {
  query: string;
  data: SearchDiscoveryResp;
  localMatches: BangumiCandidate[];
  loading: boolean;
  error: string;
  onClear: () => void;
  onRetry: () => void;
  onPageChange: (page: number) => void;
  onOpenDetail: OpenDetail;
  onAddResource: (resource: ResourceCandidate) => void;
}

export function DiscoverySearchWorkspace(props: DiscoverySearchWorkspaceProps) {
  const [tab, setTab] = useState("all");
  const hasLocal = props.localMatches.length > 0;
  const hasData = props.data.bangumiTotal > 0 || props.data.resourceTotal > 0;
  const pageCount = getSearchPageCount(
    props.data.resourceTotal,
    props.data.resourcePageSize
  );

  return (
    <section className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-none items-center justify-between gap-2 border-b border-border/60 pb-3">
        <div className="flex min-w-0 items-center gap-3">
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="h-9 w-9 shrink-0 rounded-xl border-border/75 bg-card/90 shadow-[0_1px_2px_rgba(15,23,42,0.04)] active:scale-95 motion-reduce:transform-none"
            aria-label="返回季度放送表"
            onClick={props.onClear}
          >
            <ArrowLeft className="h-4 w-4" />
          </Button>
          <div className="min-w-0">
            <h2 className="truncate text-base font-bold tracking-tight sm:text-lg">
              搜索「{props.query}」
            </h2>
            <p
              role="status"
              className="text-xs tabular-nums text-muted-foreground"
            >
              {props.loading && !hasData
                ? hasLocal
                  ? "先显示本季匹配，正在搜索全站…"
                  : "正在搜索全站…"
                : hasLocal
                  ? "本季匹配"
                  : `${props.data.bangumiTotal} 部番剧 · ${props.data.resourceTotal} 条资源`}
            </p>
          </div>
        </div>
        {props.loading && (
          <Loader2 className="h-4 w-4 shrink-0 animate-spin text-primary motion-reduce:animate-none" />
        )}
      </div>

      {(props.data.warning || (props.error && (hasData || hasLocal))) && (
        <div
          role="status"
          className="mt-3 flex items-center justify-between gap-2 rounded-xl border border-border/70 bg-card/80 px-4 py-2 text-xs text-muted-foreground"
        >
          <span>{props.error || props.data.warning}</span>
          <Button
            variant="ghost"
            size="sm"
            className="h-7 rounded-lg px-2.5 text-xs"
            disabled={props.loading}
            onClick={props.onRetry}
          >
            重试
          </Button>
        </div>
      )}
      {hasLocal ? (
        <div className="min-h-0 flex-1 overflow-y-auto py-4">
          <SearchBangumiGrid
            bangumis={props.localMatches}
            onOpenDetail={props.onOpenDetail}
          />
        </div>
      ) : props.loading && !hasData ? (
        <div className="min-h-0 flex-1 overflow-y-auto pt-4">
          <PosterGridSkeleton count={8} />
        </div>
      ) : props.error && !hasData ? (
        <DiscoveryErrorState
          title="搜索失败"
          description={props.error}
          onRetry={props.onRetry}
        />
      ) : !hasData ? (
        <EmptyDiscoveryState
          title="没有找到相关内容"
          description="尝试使用更短的番剧名称、日文标题或字幕组名称。"
        />
      ) : (
        <Tabs
          value={tab}
          onValueChange={setTab}
          className="flex min-h-0 flex-1 flex-col pt-3.5"
        >
          <TabsList className="grid h-10 w-full max-w-xs flex-none grid-cols-3 rounded-xl border border-border/70 bg-muted/75 p-1 shadow-[0_1px_2px_rgba(15,23,42,0.04)]">
            <TabsTrigger
              value="all"
              className="rounded-lg text-xs font-semibold data-[state=active]:bg-background data-[state=active]:text-primary data-[state=active]:shadow-sm"
            >
              全部
            </TabsTrigger>
            <TabsTrigger
              value="bangumi"
              className="rounded-lg text-xs font-semibold data-[state=active]:bg-background data-[state=active]:text-primary data-[state=active]:shadow-sm"
            >
              番剧
            </TabsTrigger>
            <TabsTrigger
              value="resource"
              className="rounded-lg text-xs font-semibold data-[state=active]:bg-background data-[state=active]:text-primary data-[state=active]:shadow-sm"
            >
              资源
            </TabsTrigger>
          </TabsList>
          <div
            key={props.data.resourcePage}
            className="min-h-0 flex-1 overflow-y-auto py-4"
          >
            <TabsContent value="all" className="mt-0 space-y-8">
              {props.data.bangumis.length > 0 && (
                <SearchSection title="番剧" count={props.data.bangumiTotal}>
                  <SearchBangumiGrid
                    bangumis={props.data.bangumis}
                    onOpenDetail={props.onOpenDetail}
                  />
                </SearchSection>
              )}
              {props.data.resources.length > 0 && (
                <SearchSection title="资源" count={props.data.resourceTotal}>
                  <ResourceList
                    resources={props.data.resources}
                    onAddResource={props.onAddResource}
                  />
                  <ResourcePagination
                    page={props.data.resourcePage}
                    pageCount={pageCount}
                    loading={props.loading}
                    onPageChange={props.onPageChange}
                  />
                </SearchSection>
              )}
            </TabsContent>
            <TabsContent value="bangumi" className="mt-0">
              {props.data.bangumis.length > 0 ? (
                <SearchBangumiGrid
                  bangumis={props.data.bangumis}
                  onOpenDetail={props.onOpenDetail}
                />
              ) : (
                <EmptyDiscoveryState
                  title="没有番剧结果"
                  description="可以切换到资源页签继续查找单集或合集。"
                />
              )}
            </TabsContent>
            <TabsContent value="resource" className="mt-0">
              <ResourceList
                resources={props.data.resources}
                onAddResource={props.onAddResource}
              />
              <ResourcePagination
                page={props.data.resourcePage}
                pageCount={pageCount}
                loading={props.loading}
                onPageChange={props.onPageChange}
              />
            </TabsContent>
          </div>
        </Tabs>
      )}
    </section>
  );
}

function SearchSection({
  title,
  count,
  children,
}: {
  title: string;
  count: number;
  children: React.ReactNode;
}) {
  return (
    <section>
      <div className="mb-3.5 flex items-center gap-2">
        <h3 className="text-sm font-semibold tracking-tight text-foreground">
          {title}
        </h3>
        <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[11px] font-semibold tabular-nums text-muted-foreground">
          {count}
        </span>
      </div>
      {children}
    </section>
  );
}

function SearchBangumiGrid({
  bangumis,
  onOpenDetail,
}: {
  bangumis: BangumiCandidate[];
  onOpenDetail: OpenDetail;
}) {
  return (
    <div className={discoveryPosterGridClassName}>
      {bangumis.map((item) => (
        <BangumiPosterCard
          key={item.bangumiID}
          item={item}
          onOpenDetail={onOpenDetail}
          showDate
        />
      ))}
    </div>
  );
}

function ResourcePagination({
  page,
  pageCount,
  loading,
  onPageChange,
}: {
  page: number;
  pageCount: number;
  loading: boolean;
  onPageChange: (page: number) => void;
}) {
  if (pageCount <= 1) return null;
  return (
    <nav
      aria-label="资源结果分页"
      className="mt-6 flex items-center justify-between border-t border-border/60 pt-4"
    >
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="h-8 rounded-lg border-border/75 bg-card/85 text-xs"
        disabled={loading || page <= 1}
        onClick={() => onPageChange(page - 1)}
      >
        <ChevronLeft className="h-3.5 w-3.5" />
        上一页
      </Button>
      <span className="text-xs font-medium tabular-nums text-muted-foreground">
        {page} / {pageCount}
      </span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="h-8 rounded-lg border-border/75 bg-card/85 text-xs"
        disabled={loading || page >= pageCount}
        onClick={() => onPageChange(page + 1)}
      >
        下一页
        <ChevronRight className="h-3.5 w-3.5" />
      </Button>
    </nav>
  );
}
