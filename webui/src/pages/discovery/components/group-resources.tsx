import { Loader2 } from "lucide-react";

import type {
  DiscoverySource,
  ReleaseGroupCandidate,
  ResourceCandidate,
} from "@/api/discovery";
import { Button } from "@/components/ui/button";
import { extractErrorMessage } from "@/utils/error";

import { useGroupResources } from "../hooks/use-bangumi-detail";
import { ResourceList } from "./resource-list";

interface GroupResourcesProps {
  source: DiscoverySource;
  bangumiID: string;
  group: ReleaseGroupCandidate;
  isMovie: boolean;
  onAddResource: (resource: ResourceCandidate) => void;
}

// Mounted only while browsing one group. An error here never prevents
// browsing or subscribing to other groups.
export function GroupResources(props: GroupResourcesProps) {
  const query = useGroupResources(
    props.source,
    props.bangumiID,
    props.group.groupID
  );
  const page = query.data?.pages[0];
  const rows = page?.resources ?? [];
  const notice = page?.notice;

  return (
    <div className="space-y-3">
      {page && (
        <ResourceList
          groupName={props.group.name}
          resources={rows}
          isMovie={props.isMovie}
          onAddResource={props.onAddResource}
        />
      )}
      {query.isFetching ? (
        <div
          role="status"
          className="flex items-center justify-center gap-2 py-4 text-xs font-medium text-muted-foreground"
        >
          <Loader2 className="h-4 w-4 animate-spin text-primary motion-reduce:animate-none" />
          {page ? "正在加载更多资源" : "正在加载资源"}
        </div>
      ) : query.error ? (
        <div
          role="alert"
          className="flex items-center justify-between gap-3 rounded-xl border border-destructive/20 bg-destructive/5 px-3.5 py-2.5"
        >
          <span className="text-xs text-destructive">
            {extractErrorMessage(query.error)}
          </span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-7 rounded-lg px-2.5 text-xs"
            onClick={() =>
              void (query.isFetchNextPageError
                ? query.fetchNextPage()
                : query.refetch())
            }
          >
            重试
          </Button>
        </div>
      ) : query.hasNextPage ? (
        <Button
          type="button"
          className="h-9 w-full rounded-xl border-dashed border-border/80 bg-muted/30 text-xs font-semibold text-muted-foreground hover:bg-muted/60 hover:text-foreground"
          variant="outline"
          onClick={() => void query.fetchNextPage()}
        >
          加载更多资源
        </Button>
      ) : notice ? (
        <p className="py-1 text-center text-xs text-muted-foreground">
          {notice}
        </p>
      ) : null}
    </div>
  );
}
