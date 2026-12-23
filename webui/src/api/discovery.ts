import { http } from "./index";
import type { ParseRSSResponse } from "./subscription";

export const SeasonSet = {
  Winter: "winter",
  Spring: "spring",
  Summer: "summer",
  Fall: "fall",
} as const;

export type Season = (typeof SeasonSet)[keyof typeof SeasonSet];
export type DiscoverySource = "mikan" | "anibt";

export interface DiscoverySourceSpec {
  id: DiscoverySource;
  label: string;
  compactPrefix?: string;
  compactSuffix?: string;
  unknownWeekdayLabel: string;
  bangumiIDField: "mikanBangumiID" | "bgmID";
  groupIDField: "mikanSubgroupID" | "groupSlug";
}

export const discoverySources: readonly DiscoverySourceSpec[] = [
  {
    id: "mikan",
    label: "蜜柑计划",
    compactPrefix: "蜜柑",
    compactSuffix: "计划",
    unknownWeekdayLabel: "番剧",
    bangumiIDField: "mikanBangumiID",
    groupIDField: "mikanSubgroupID",
  },
  {
    id: "anibt",
    label: "AniBT",
    unknownWeekdayLabel: "放送日待定",
    bangumiIDField: "bgmID",
    groupIDField: "groupSlug",
  },
];

const sourceSpecMap: Record<DiscoverySource, DiscoverySourceSpec> =
  Object.fromEntries(
    discoverySources.map((spec) => [spec.id, spec])
  ) as Record<DiscoverySource, DiscoverySourceSpec>;

export const sourceLabels: Record<DiscoverySource, string> = Object.fromEntries(
  discoverySources.map((spec) => [spec.id, spec.label])
) as Record<DiscoverySource, string>;

export function isDiscoverySource(
  value: string | null | undefined
): value is DiscoverySource {
  return Boolean(value && value in sourceSpecMap);
}

export function getDiscoverySource(
  source: DiscoverySource
): DiscoverySourceSpec {
  return sourceSpecMap[source];
}

export function getAlternativeSource(source: DiscoverySource): DiscoverySource {
  const index = discoverySources.findIndex((item) => item.id === source);
  const next = discoverySources[(index + 1) % discoverySources.length];
  return next.id;
}

export interface BangumiCandidate {
  bangumiID: string;
  name: string;
  posterURL: string;
  weekday: number;
  airStartDate: string;
  episodeTotalText?: string;
  subscribedGroupCount?: number;
  releaseGroupsKnownEmpty?: boolean;
}

export interface ReleaseGroupCandidate {
  groupID: string;
  name: string;
  updatedAt?: string;
  resourceCount?: number;
  latestEpisode?: number;
  subscribed: boolean;
  subscriptionID?: string;
  previousMaxPriority?: number;
}

export interface ResourceCandidate {
  title: string;
  magnetLink: string;
  size: string;
  publishedAt?: string;
  releaseGroup: string;
  suggestedDownloadType: "tv" | "movie";
}

export interface GroupResources {
  resources: ResourceCandidate[];
  nextTake?: number;
  notice?: string;
}

export interface SearchDiscoveryResp {
  bangumis: BangumiCandidate[];
  resources: ResourceCandidate[];
  bangumiTotal: number;
  resourceTotal: number;
  resourcePage: number;
  resourcePageSize: number;
  warning?: string;
}

export interface BangumiDetail {
  name: string;
  posterURL: string;
  airStartDate: string;
  episodeTotalText: string;
  overview: string;
  releaseGroups: ReleaseGroupCandidate[];
}

export const DISCOVERY_SEARCH_PAGE_SIZE = 20;

// The Mikan endpoints also serve existing API clients. Keep their wire
// identifiers separate from Bangumi subject IDs and AniBT group slugs.
type RawBangumi = Omit<BangumiCandidate, "bangumiID"> & {
  mikanBangumiID?: string;
  bgmID?: string;
};

type RawGroup = Omit<ReleaseGroupCandidate, "groupID"> & {
  mikanSubgroupID?: string;
  groupSlug?: string;
};

function normalizeBangumis(source: DiscoverySource, items: RawBangumi[]) {
  const field = getDiscoverySource(source).bangumiIDField;
  return items.map(({ mikanBangumiID, bgmID, ...item }) => {
    const bangumiID = { mikanBangumiID, bgmID }[field];
    if (!bangumiID) throw new Error("来源未返回番剧标识");
    return { ...item, bangumiID };
  });
}

export const discoveryAPI = {
  async listBangumis(
    source: DiscoverySource,
    params: { year: number; season: Season; refresh?: boolean },
    signal: AbortSignal
  ): Promise<BangumiCandidate[]> {
    const items = await http.get<RawBangumi[]>(
      `/discovery/${source}/bangumis`,
      { params, signal }
    );
    return normalizeBangumis(source, items);
  },

  async search(
    source: DiscoverySource,
    params: { q: string; page: number; refresh?: boolean },
    signal: AbortSignal
  ): Promise<SearchDiscoveryResp> {
    const result = await http.get<
      Omit<SearchDiscoveryResp, "bangumis"> & { bangumis: RawBangumi[] }
    >(`/discovery/${source}/search`, {
      params: { ...params, pageSize: DISCOVERY_SEARCH_PAGE_SIZE },
      signal,
    });
    return { ...result, bangumis: normalizeBangumis(source, result.bangumis) };
  },

  async getPreview(
    source: DiscoverySource,
    id: string,
    signal: AbortSignal
  ): Promise<BangumiDetail> {
    const field = getDiscoverySource(source).groupIDField;
    const result = await http.get<
      Omit<BangumiDetail, "releaseGroups"> & { releaseGroups: RawGroup[] }
    >(`/discovery/${source}/bangumis/${encodeURIComponent(id)}/preview`, {
      signal,
    });
    return {
      ...result,
      releaseGroups: result.releaseGroups.map(
        ({ mikanSubgroupID, groupSlug, ...group }) => {
          const groupID = { mikanSubgroupID, groupSlug }[field];
          if (!groupID) throw new Error("来源未返回字幕组标识");
          return { ...group, groupID };
        }
      ),
    };
  },

  getGroupResources(
    source: DiscoverySource,
    id: string,
    groupID: string,
    take: number,
    signal: AbortSignal
  ): Promise<GroupResources> {
    return http.get(
      `/discovery/${source}/bangumis/${encodeURIComponent(id)}/groups/${encodeURIComponent(groupID)}/resources`,
      { params: { take: take || undefined }, signal }
    );
  },

  parseCandidateRSS(
    source: DiscoverySource,
    id: string,
    groupID: string,
    signal: AbortSignal,
    tmdbID?: number
  ): Promise<ParseRSSResponse> {
    const spec = getDiscoverySource(source);
    return http.post(
      `/discovery/${source}/rss/parse`,
      {
        [spec.bangumiIDField]: id,
        [spec.groupIDField]: groupID,
        tmdbID,
      },
      { signal }
    );
  },
};
