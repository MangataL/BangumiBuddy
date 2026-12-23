import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";

import {
  discoveryAPI,
  discoverySources,
  isDiscoverySource,
  type BangumiCandidate,
  type DiscoverySource,
  type ReleaseGroupCandidate,
  type ResourceCandidate,
} from "@/api/discovery";
import magnetAPI, { DownloadTypeSet, type DownloadType } from "@/api/magnet";
import type { ParseRSSResponse } from "@/api/subscription";
import { ConfirmSubscriptionDialog } from "@/components/subscription/confirm-subscription-dialog";
import { useToast } from "@/hooks/useToast";
import { extractErrorMessage } from "@/utils/error";

import { BangumiInspector } from "./components/bangumi-inspector";
import { DiscoverySearchWorkspace } from "./components/discovery-search-workspace";
import { SourceAlternative } from "./components/discovery-state-views";
import { DiscoveryToolbar } from "./components/discovery-toolbar";
import { ManualTMDBParseDialog } from "./components/manual-tmdb-parse-dialog";
import { ResourceConfirmDialog } from "./components/resource-confirm-dialog";
import { ScheduleWorkspace } from "./components/schedule-workspace";
import { matchSeasonBangumis } from "./discovery-options";
import { useBangumiDetail } from "./hooks/use-bangumi-detail";
import { useDiscoverySearch } from "./hooks/use-discovery-search";
import { useSeasonDiscovery } from "./hooks/use-season-discovery";
import {
  isTMDBMatchFailure,
  resolveDiscoveryBangumiName,
} from "./parse-fallback";
import { getDefaultSubscriptionPriority } from "./subscription-defaults";

interface ManualParseContext {
  group: ReleaseGroupCandidate;
  errorMessage: string;
  suggestedName: string;
}

const sourceKey = "discovery.source";
const subscriptionQueries = {
  queryKey: ["discovery"],
  predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
    queryKey[2] !== "resources",
};

export default function DiscoveryPage() {
  const navigate = useNavigate();
  const { toast } = useToast();
  const client = useQueryClient();
  const [source, setSource] = useState<DiscoverySource>(() => {
    const saved = localStorage.getItem(sourceKey);
    return isDiscoverySource(saved) ? saved : discoverySources[0].id;
  });
  const search = useDiscoverySearch(source);
  const searchMode = Boolean(search.submittedQuery);
  const schedule = useSeasonDiscovery(source, !searchMode);
  const [selection, setSelection] = useState<{
    item: BangumiCandidate;
    showOverview: boolean;
  }>();
  const detail = useBangumiDetail(source, selection?.item.bangumiID);
  const [confirmation, setConfirmation] = useState<{
    response: ParseRSSResponse;
    priority: number;
  }>();
  const [resource, setResource] = useState<ResourceCandidate>();
  const [resourceSubmitting, setResourceSubmitting] = useState(false);
  const [downloadType, setDownloadType] = useState<DownloadType>(
    DownloadTypeSet.TV
  );
  const [manualParse, setManualParse] = useState<ManualParseContext>();
  const [parsingGroupID, setParsingGroupID] = useState<string>();
  const parseController = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      parseController.current?.abort();
      // Subscriptions can change on the management page. Revalidate their
      // badges on return without fetching anything as the user leaves.
      void client.invalidateQueries({
        ...subscriptionQueries,
        refetchType: "none",
      });
    };
  }, [client]);

  const cancelParse = () => {
    parseController.current?.abort();
    parseController.current = null;
    setParsingGroupID(undefined);
    setManualParse(undefined);
  };

  const closeDetail = () => {
    cancelParse();
    setSelection(undefined);
  };

  const parseCandidate = async (
    group: ReleaseGroupCandidate,
    tmdbID?: number
  ) => {
    if (!selection) return;
    const { bangumiID } = selection.item;
    parseController.current?.abort();
    const controller = new AbortController();
    parseController.current = controller;
    setParsingGroupID(group.groupID);
    try {
      const response = await discoveryAPI.parseCandidateRSS(
        source,
        bangumiID,
        group.groupID,
        controller.signal,
        tmdbID
      );
      if (controller.signal.aborted) return;
      setConfirmation({
        // A release title can credit a collaborator instead of the selected group.
        response: {
          ...response,
          releaseGroup: group.name || response.releaseGroup,
        },
        priority: getDefaultSubscriptionPriority(group),
      });
      setManualParse(undefined);
    } catch (error) {
      if (controller.signal.aborted) return;
      const errorMessage = extractErrorMessage(error);
      if (tmdbID || !isTMDBMatchFailure(errorMessage)) {
        toast({
          title: "字幕组解析失败",
          description: errorMessage,
          variant: "destructive",
        });
        return;
      }
      setManualParse({
        group,
        errorMessage,
        suggestedName: resolveDiscoveryBangumiName(
          detail.data?.name,
          selection.item.name,
          errorMessage
        ),
      });
    } finally {
      if (parseController.current === controller) {
        parseController.current = null;
        setParsingGroupID(undefined);
      }
    }
  };

  const openResourceDialog = (next: ResourceCandidate) => {
    setDownloadType(next.suggestedDownloadType);
    setResource(next);
  };

  const addResource = async () => {
    if (!resource || resourceSubmitting) return;
    setResourceSubmitting(true);
    try {
      const task = await magnetAPI.addTask(resource.magnetLink, downloadType);
      setResource(undefined);
      navigate(`/download?taskID=${task.taskID}`);
    } catch (error) {
      toast({
        title: "创建下载任务失败",
        description: extractErrorMessage(error),
        variant: "destructive",
      });
    } finally {
      setResourceSubmitting(false);
    }
  };

  const openDetail = (item: BangumiCandidate, showOverview = false) => {
    cancelParse();
    setSelection({ item, showOverview });
  };

  const changeSource = (next: DiscoverySource) => {
    if (source === next) return;
    closeDetail();
    search.setPage(1);
    setSource(next);
    localStorage.setItem(sourceKey, next);
  };

  const current = searchMode ? search : schedule;

  return (
    <div className="flex h-full min-h-0 flex-col gap-3 overflow-hidden sm:gap-4">
      <DiscoveryToolbar
        source={source}
        year={schedule.year}
        season={schedule.season}
        query={search.query}
        loading={current.loading}
        onSourceChange={changeSource}
        onYearChange={(year) => {
          search.clear();
          schedule.setYear(year);
        }}
        onSeasonChange={(season) => {
          search.clear();
          schedule.setSeason(season);
        }}
        onQueryChange={search.setQuery}
        onSearch={search.submit}
        onClear={search.clear}
        onRefresh={current.refresh}
      />

      {current.loading && (
        <SourceAlternative
          key={`${source}-${search.submittedQuery}-${schedule.year}-${schedule.season}`}
          source={source}
          waiting
          onSwitch={changeSource}
        />
      )}

      {searchMode ? (
        <DiscoverySearchWorkspace
          key={`${source}-${search.submittedQuery}`}
          query={search.submittedQuery}
          data={search.data}
          localMatches={
            search.hasResponse
              ? []
              : matchSeasonBangumis(schedule.bangumis, search.submittedQuery)
          }
          loading={search.loading}
          error={search.error}
          onClear={search.clear}
          onRetry={search.refresh}
          onPageChange={search.setPage}
          onOpenDetail={openDetail}
          onAddResource={openResourceDialog}
        />
      ) : (
        <ScheduleWorkspace
          key={`${source}-${schedule.year}-${schedule.season}`}
          bangumis={schedule.bangumis}
          activeWeekday={schedule.activeWeekday}
          currentWeekday={schedule.currentWeekday}
          loading={schedule.loading}
          error={schedule.error}
          onActiveWeekdayChange={schedule.setActiveWeekday}
          onRetry={schedule.refresh}
          onOpenDetail={openDetail}
        />
      )}

      {selection && (
        <BangumiInspector
          key={selection.item.bangumiID}
          source={source}
          item={selection.item}
          showOverview={selection.showOverview}
          detail={detail.data}
          error={detail.error}
          parsingGroupID={parsingGroupID}
          onClose={closeDetail}
          onSearchElsewhere={(next) => {
            changeSource(next);
            search.findByName(selection.item.name);
          }}
          onRetry={() => void detail.refetch()}
          onAddGroup={parseCandidate}
          onViewSubscription={(id) =>
            navigate(`/?subscriptionID=${encodeURIComponent(id)}`)
          }
          onAddResource={openResourceDialog}
        />
      )}

      <ResourceConfirmDialog
        resource={resource}
        submitting={resourceSubmitting}
        downloadType={downloadType}
        onDownloadTypeChange={setDownloadType}
        onOpenChange={(open) => {
          if (!open && !resourceSubmitting) setResource(undefined);
        }}
        onConfirm={addResource}
      />

      <ManualTMDBParseDialog
        open={Boolean(manualParse)}
        errorMessage={manualParse?.errorMessage ?? ""}
        suggestedName={manualParse?.suggestedName ?? ""}
        releaseGroupName={manualParse?.group.name ?? ""}
        submitting={Boolean(parsingGroupID)}
        onOpenChange={(open) => !open && cancelParse()}
        onConfirm={(tmdbID) =>
          manualParse && void parseCandidate(manualParse.group, tmdbID)
        }
      />

      {confirmation && (
        <ConfirmSubscriptionDialog
          key={confirmation.response.rssLink}
          parseRSSRsp={confirmation.response}
          defaultPriority={confirmation.priority}
          onClose={() => setConfirmation(undefined)}
          onSubscribed={() =>
            void client.invalidateQueries(subscriptionQueries)
          }
        />
      )}
    </div>
  );
}
