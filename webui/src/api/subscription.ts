import { http } from "./index";
import type { TMDBSeason } from "./meta";

// RSS解析响应类型
export interface ParseRSSResponse {
  name: string;
  season: number;
  seasons: TMDBSeason[];
  recommendationDate?: string;
  year: string;
  tmdbID: number;
  rssLink: string;
  releaseGroup: string;
  episodeTotalNum: number;
  airWeekday: number | null;
  posterURL: string;
  backdropURL: string;
}

// 订阅请求类型
export interface SubscribeRequest {
  rssLink: string;
  season: number;
  includeRegs: string[];
  excludeRegs: string[];
  episodeOffset: number;
  priority: number;
  tmdbID: number;
  releaseGroup: string;
  episodeLocation: string;
  episodeTotalNum: number;
  airWeekday: number;
}

// 番剧详情接口
export interface Bangumi {
  subscriptionID: string;
  name: string;
  rssLink: string;
  active: boolean;
  includeRegs: string[];
  excludeRegs: string[];
  priority: number;
  episodeOffset: number;
  season: number;
  year: string;
  tmdbID: number;
  releaseGroup: string;
  episodeLocation: string;
  posterURL: string;
  airWeekday: number;
  episodeTotalNum: number;
  lastAirEpisode: number;
  backdropURL: string;
  overview: string;
  genres: string;
}

// 番剧基础信息类型
export interface ReleaseGroupSubscription {
  subscriptionID: string;
  releaseGroup: string;
  episodeTotalNum: number;
  lastAirEpisode: number;
  episodeOffset?: number;
  priority: number;
  active: boolean;
}

export interface BangumiBase {
  bangumiName: string;
  season: number;
  posterURL: string;
  airWeekday: number;
  releaseGroups: ReleaseGroupSubscription[];
}

// RSS匹配项（与后端types.go中的RSSMatch结构保持一致）
export interface RSSMatch {
  title?: string;
  guid: string;
  match: boolean;
  processed: boolean;
  publishedAt: string;
}

interface SeasonEpisode {
  season: number;
  episode: number;
}

export interface EpisodePreview extends Partial<SeasonEpisode> {
  transferredEpisode?: SeasonEpisode;
}

export interface TorrentFile extends EpisodePreview {
  fileName: string;
  linkName?: string;
}

// 订阅日历项类型
export interface CalendarItem {
  bangumiName: string;
  posterURL: string;
  season: number;
}

// 订阅日历响应类型，根据星期分组
export interface SubscriptionCalendarResponse {
  [weekday: number]: CalendarItem[];
}

export const TorrentStatusSet = {
  Downloading: "downloading",
  Downloaded: "downloaded",
  Transferred: "transferred",
  TransferredError: "transferredError",
  DownloadError: "downloadError",
  DownloadPaused: "downloadPaused",
} as const;

export type TorrentStatus =
  (typeof TorrentStatusSet)[keyof typeof TorrentStatusSet];

export type TorrentEffectiveStatus = "active" | "partial" | "superseded" | "none";

export interface Torrent extends EpisodePreview {
  name: string;
  hash: string;
  status: TorrentStatus;
  statusDetail: string;
  downloadSpeed: number;
  progress: number;
  rssGUID: string;
  createdAt: string;
  collection?: boolean;
  effectiveStatus?: TorrentEffectiveStatus;
  activeReleaseGroup?: string;
  duplicated?: boolean;
}

export type EpisodeFileStatus =
  | "active"
  | "superseded"
  | "untransferred"
  | "downloading"
  | "downloaded"
  | "error";

export interface EpisodeFile {
  subscriptionID: string;
  releaseGroup: string;
  priority: number;
  torrentHash: string;
  torrentName: string;
  rssGUID: string;
  collection: boolean;
  fileName: string;
  linkName?: string;
  torrentStatus: TorrentStatus;
  effectiveStatus: EpisodeFileStatus;
  createdAt: string;
}

export interface BangumiEpisode {
  episode: number;
  season: number;
  duplicated: boolean;
  activeReleaseGroup?: string;
  files: EpisodeFile[];
}

export interface BangumiEpisodesResp {
  bangumiName: string;
  season: number;
  releaseGroups: ReleaseGroupSubscription[];
  duplicateEpisodeCount: number;
  episodes: BangumiEpisode[];
}

export interface RecentUpdatedTorrent extends EpisodePreview {
  hash: string;
  posterURL: string;
  bangumiName: string;
  releaseGroup: string;
  season: number;
  collection?: boolean;
  createdAt: string;
  rssItem: string;
  torrentName: string;
  status: TorrentStatus;
  statusDetail: string;
}

export interface ListRecentUpdatedTorrentsResp {
  total: number;
  torrents: RecentUpdatedTorrent[];
}

export interface ListRecentUpdatedTorrentsReq {
  start_time: string;
  end_time: string;
  page: number;
  page_size: number;
}

export const subscriptionAPI = {
  // 解析RSS链接
  parseRSS: async (
    data: { rssLink: string; tmdbID?: number },
    signal?: AbortSignal
  ): Promise<ParseRSSResponse> => {
    return http.get("/bangumis/rss", {
      signal,
      params: {
        rss_link: data.rssLink,
        tmdb_id: data.tmdbID,
      },
    });
  },

  // 订阅番剧
  subscribe: async (data: SubscribeRequest): Promise<Bangumi> => {
    return http.post("/bangumis", data);
  },

  // 卡片和字幕组不依赖可清理标记，后者由首页单独查询。
  listBangumisBase: async (
    params?: {
      fuzz_name?: string;
      active?: boolean;
      name?: string;
      season?: number;
    },
    signal?: AbortSignal
  ): Promise<BangumiBase[]> => {
    return http.get("/bangumis/base", { params: { ...params, summary: true }, signal });
  },

  listCleanableSubscriptionIDs: async (
    params?: { active?: boolean },
    signal?: AbortSignal
  ): Promise<string[]> => {
    return http.get("/bangumis/cleanable", { params, signal });
  },

  // 获取单个番剧详细信息
  getBangumi: async (id: string, signal?: AbortSignal): Promise<Bangumi> => {
    return http.get(`/bangumis/${id}`, { signal });
  },

  // 获取番剧的RSS匹配情况
  getRSSMatch: async (id: string, signal?: AbortSignal): Promise<RSSMatch[]> => {
    const response: RSSMatch[] = await http.get(`/bangumis/${id}/rss_match`, { signal });
    return response;
  },

  // 预览RSS匹配
  previewRSSMatch: async (
    data: { rssLink: string; includeRegs: string[]; excludeRegs: string[] },
    signal?: AbortSignal
  ): Promise<RSSMatch[]> => {
    return http.post("/bangumis/rss_match/preview", data, { signal });
  },

  // 标记RSS记录的处理状态
  markRSSRecord: async (id: string, guids: string[], processed: boolean) => {
    return http.post(`/bangumis/${id}/rss_match`, {
      guids,
      processed,
    });
  },

  // 更新订阅配置
  updateSubscription: async (
    id: string,
    data: {
      active: boolean;
      includeRegs: string[];
      excludeRegs: string[];
      priority: number;
      episodeOffset: number;
      episodeLocation: string;
      episodeTotalNum: number;
      airWeekday: number;
    }
  ) => {
    return http.put(`/bangumis/${id}`, data);
  },

  // 处理番剧订阅（手动触发下载检查）
  handleSubscription: async (id: string) => {
    return http.post(`/bangumis/${id}/download`);
  },

  // 获取番剧的torrents
  getBangumiTorrents: async (id: string, signal?: AbortSignal): Promise<Torrent[]> => {
    return http.get(`/bangumis/${id}/torrents`, { signal });
  },

  // 获取番剧全部本地单集与各字幕组状态总览
  getBangumiEpisodes: async (id: string, signal?: AbortSignal): Promise<BangumiEpisodesResp> => {
    return http.get(`/bangumis/${id}/episodes`, { signal });
  },

  // 获取订阅日历
  getSubscriptionCalendar: async (): Promise<SubscriptionCalendarResponse> => {
    return http.get(`/bangumis/calendar`);
  },

  // 删除订阅
  deleteSubscription: async (
    id: string,
    deleteFiles: boolean = false
  ): Promise<void> => {
    return http.delete(`/bangumis/${id}`, {
      params: { delete_files: deleteFiles },
    });
  },

  // 删除种子
  deleteTorrent: async (hash: string, deleteOriginFiles: boolean) => {
    await http.delete(`/torrents/${hash}`, {
      params: {
        delete_origin_files: deleteOriginFiles,
      },
    });
  },

  // 转移种子
  transferTorrent: async (hash: string) => {
    await http.post(`/torrents/${hash}/transfer`);
  },

  // 获取种子文件
  getTorrentFiles: async (hash: string, signal?: AbortSignal): Promise<TorrentFile[]> => {
    return http.get(`/torrents/${hash}/files`, { signal });
  },

  // 获取近期更新的种子
  listRecentUpdatedTorrents: async (
    params: ListRecentUpdatedTorrentsReq,
    signal?: AbortSignal
  ): Promise<ListRecentUpdatedTorrentsResp> => {
    return http.get(`/torrents/recent`, { params, signal });
  },
};

export default subscriptionAPI;
