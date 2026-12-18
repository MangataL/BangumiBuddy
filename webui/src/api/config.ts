import { http } from "./index";

// 下载器配置类型
export interface DownloaderConfig {
  downloadType: string;
  qbittorrent: {
    host: string;
    username: string;
    password: string;
  };
}

// 下载管理器配置类型
export interface DownloadManagerConfig {
  tvSavePath: string;
  movieSavePath: string;
}

// TMDB配置类型
export interface TMDBConfig {
  tmdbToken: string;
  alternateURL: boolean;
}

export interface WashConfig {
  enablePriorityEpisodeWash: boolean;
  enableScheduledGroupWash: boolean;
  scheduledWashCron: string;
  enableSameGroupVersionWash: boolean;
}

export const DEFAULT_SCHEDULED_WASH_CRON = "0 4 * * *";

export const DEFAULT_WASH_CONFIG: WashConfig = {
  enablePriorityEpisodeWash: false,
  enableScheduledGroupWash: false,
  scheduledWashCron: DEFAULT_SCHEDULED_WASH_CRON,
  enableSameGroupVersionWash: false,
};

export type WashMode = "scheduled_group" | "same_group_version";

export interface WashRunRequest {
  mode: WashMode;
  dryRun: boolean;
  targetSubscriptionIDs?: string[];
  targetHashes?: string[];
}

export interface WashSubscriptionTarget {
  subscriptionID: string;
  bangumiName: string;
  season: number;
  releaseGroup: string;
  priority: number;
  torrentCount: number;
  torrentNames?: string[];
  activeGroups: string[];
  reason: string;
}

export interface WashTorrentTarget {
  hash: string;
  subscriptionID: string;
  bangumiName: string;
  season: number;
  releaseGroup: string;
  priority: number;
  torrentName: string;
  rssGUID: string;
  episodes: number[];
  collection: boolean;
  timeBasis: string;
  oldTime: string;
  replacedByHash: string;
  replacedByName: string;
  replacedByGroup: string;
  replacedByTime: string;
  reason: string;
}

export interface WashFailure {
  targetID: string;
  name: string;
  error: string;
}

export interface WashRunResponse {
  mode: WashMode;
  dryRun: boolean;
  subscriptionTargets: WashSubscriptionTarget[];
  torrentTargets: WashTorrentTarget[];
  deletedSubscriptions: number;
  deletedTorrents: number;
  skippedCount: number;
  failures: WashFailure[];
}

// 订阅配置类型
export interface SubscriptionConfig {
  rssCheckInterval: number;
  includeRegs: string[];
  excludeRegs: string[];
  autoStop: boolean;
}

export interface DiscoveryConfig {
  mikanHost: string;
}

export interface NetworkConfig {
  proxyEnabled: boolean;
  proxyType: "http" | "socks5";
  proxyHost: string;
  proxyPort: number;
}

// 字幕重命名配置类型
export interface SubtitleRenameConfig {
  enabled: boolean;
  simpleChineseExts: string[];
  simpleChineseRenameExt: string;
  traditionalChineseExts: string[];
  traditionalChineseRenameExt: string;
}

// 文件转移配置类型
export interface TransferConfig {
  interval: number;
  tvPath: string;
  tvFormat: string;
  transferType: string;
  subtitleRename: SubtitleRenameConfig;
  moviePath: string;
  movieFormat: string;
  enableSubtitleSubset: boolean; // 是否开启字幕子集化
  ignoreSubsetError: boolean; // 是否忽略子集化错误
}

// 字幕操作器配置类型
export interface SubtitleOperatorConfig {
  useOTF: boolean; // 使用OTF字体
  useSimilarFont: boolean; // 使用相似字体
  useSystemFontsDir: boolean; // 使用系统字体目录
  coverExistSubFont: boolean; // 覆盖已存在的子集字体
  generateNewFile: boolean; // 生成新文件
  checkGlyphs: boolean; // 检查字形
}

// 媒体库元数据补全配置类型
export const DEFAULT_SCRAPER_CHECK_CRON = "0 1 * * *";

export interface ScraperConfig {
  enable: boolean; // 是否启用缺失元数据补全
  checkCron: string; // 检查时间（标准 5 段 Cron 表达式）
}

// 刮削状态
export type ScrapeStatus =
  | "pending"
  | "missingTitle"
  | "missingPlot"
  | "missingImage";

// 刮削任务类型
export interface ScraperTask {
  id: number;
  tmdbID: number;
  filePath: string;
  bangumiName: string;
  posterURL: string;
  season: number;
  episode: number;
  statuses: ScrapeStatus[];
}

// 字体库状态类型
export interface FontMetaSetStats {
  needsRebuild: boolean;
  total: number; // 字体总数
  initDone: boolean; // 是否已初始化
}

// 字体库同步结果类型
export interface FontSyncResult {
  added: number;
  updated: number;
  removed: number;
  unchanged: number;
  failed: number;
  total: number;
}

// 手动上传字体入库结果类型
export interface FontImportResult {
  importedFiles: number;
  addedFaces: number;
  skippedFiles: number;
  failedDetails?: Record<string, string>;
  total: number;
}

// 字体信息类型
export interface Font {
  familyName: string;
  fullName: string;
  postScriptName: string;
  chineseFamilyName: string;
  chineseFullName: string;
  chinesePostScriptName: string;
  boldWeight: number; // 字重
  italic: boolean; // 是否斜体
  fontFileName: string;
}

// 通知配置类型
export interface NoticeConfig {
  enabled: boolean;
  type: string;
  telegram: {
    token: string;
    chatID: number;
  };
  email: {
    host: string;
    username: string;
    password: string;
    from: string;
    to: string[] | null;
    ssl: boolean;
  };
  bark: {
    serverPath: string;
    sound: string;
    interruption: string;
    autoSave: boolean;
  };
  noticePoints: {
    subscriptionUpdated: boolean;
    downloaded: boolean;
    transferred: boolean;
    washed: boolean;
    versionUpdated: boolean;
    error: boolean;
  };
}

export function normalizeWashConfig(
  wash?: Partial<WashConfig> | null
): WashConfig {
  return {
    enablePriorityEpisodeWash: Boolean(wash?.enablePriorityEpisodeWash),
    enableScheduledGroupWash: Boolean(wash?.enableScheduledGroupWash),
    scheduledWashCron:
      wash?.scheduledWashCron?.trim() || DEFAULT_SCHEDULED_WASH_CRON,
    enableSameGroupVersionWash: Boolean(wash?.enableSameGroupVersionWash),
  };
}

export function normalizeSubscriptionConfig(
  config: SubscriptionConfig
): SubscriptionConfig {
  return {
    ...config,
    includeRegs: config.includeRegs ?? [],
    excludeRegs: config.excludeRegs ?? [],
  };
}

export function normalizeNoticeConfig(
  config: Omit<NoticeConfig, "noticePoints"> & {
    noticePoints?: Partial<NoticeConfig["noticePoints"]> | null;
  }
): NoticeConfig {
  return {
    ...config,
    noticePoints: {
      subscriptionUpdated: config.noticePoints?.subscriptionUpdated ?? false,
      downloaded: config.noticePoints?.downloaded ?? false,
      transferred: config.noticePoints?.transferred ?? true,
      washed: config.noticePoints?.washed ?? true,
      versionUpdated: config.noticePoints?.versionUpdated ?? true,
      error: config.noticePoints?.error ?? true,
    },
  };
}

export interface QBittorrentConfig {
  host: string;
  username: string;
  password: string;
}

// API函数
export const configAPI = {
  // 下载器配置
  getDownloaderConfig: (): Promise<DownloaderConfig> =>
    http.get("/config/download/downloader") as Promise<DownloaderConfig>,
  setDownloaderConfig: (config: DownloaderConfig): Promise<void> =>
    http.put("/config/download/downloader", config) as Promise<void>,

  // 下载管理器配置
  getDownloadManagerConfig: (): Promise<DownloadManagerConfig> =>
    http.get("/config/download/manager") as Promise<DownloadManagerConfig>,
  setDownloadManagerConfig: (config: DownloadManagerConfig): Promise<void> =>
    http.put("/config/download/manager", config) as Promise<void>,

  // TMDB配置
  getTMDBConfig: (): Promise<TMDBConfig> =>
    http.get("/config/tmdb") as Promise<TMDBConfig>,
  setTMDBConfig: (config: TMDBConfig): Promise<void> =>
    http.put("/config/tmdb", config) as Promise<void>,

  // 订阅配置
  getSubscriptionConfig: (): Promise<SubscriptionConfig> =>
    http.get("/config/subscriber") as Promise<SubscriptionConfig>,
  setSubscriptionConfig: (config: SubscriptionConfig): Promise<void> =>
    http.put("/config/subscriber", config) as Promise<void>,

  // 自动洗版配置
  getWashConfig: (): Promise<WashConfig> =>
    http.get("/config/wash") as Promise<WashConfig>,
  setWashConfig: (config: WashConfig): Promise<void> =>
    http.put("/config/wash", config) as Promise<void>,

  // 发现源配置
  getDiscoveryConfig: (): Promise<DiscoveryConfig> =>
    http.get("/config/discovery") as Promise<DiscoveryConfig>,
  setDiscoveryConfig: (config: DiscoveryConfig): Promise<void> =>
    http.put("/config/discovery", config) as Promise<void>,

  // 网络配置
  getNetworkConfig: (): Promise<NetworkConfig> =>
    http.get("/config/network") as Promise<NetworkConfig>,
  setNetworkConfig: (config: NetworkConfig): Promise<void> =>
    http.put("/config/network", config) as Promise<void>,

  // 文件转移配置
  getTransferConfig: (): Promise<TransferConfig> =>
    http.get("/config/transfer") as Promise<TransferConfig>,
  setTransferConfig: (config: TransferConfig): Promise<void> =>
    http.put("/config/transfer", config) as Promise<void>,

  // 通知配置
  getNoticeConfig: (): Promise<NoticeConfig> =>
    http.get("/config/notice") as Promise<NoticeConfig>,
  setNoticeConfig: (config: NoticeConfig): Promise<void> =>
    http.put("/config/notice", config) as Promise<void>,

  // 字幕操作器配置
  getSubtitleOperatorConfig: (): Promise<SubtitleOperatorConfig> =>
    http.get("/config/subtitle") as Promise<SubtitleOperatorConfig>,
  setSubtitleOperatorConfig: (config: SubtitleOperatorConfig): Promise<void> =>
    http.put("/config/subtitle", config) as Promise<void>,

  // 初始化/同步字幕字体库（默认增量同步，force=true 为全量重建）
  initSubtitleFontMetaSet: (force: boolean = false): Promise<FontSyncResult> =>
    http.post("/subtitle/meta-sets", undefined, {
      params: force ? { force: true } : undefined,
    }) as Promise<FontSyncResult>,

  // 手动上传字体或字体压缩包并增量入库
  uploadFonts: (files: File[]): Promise<FontImportResult> => {
    const formData = new FormData();
    files.forEach((file) => {
      formData.append("files", file, file.name);
    });
    return http.post<FontImportResult>("/subtitle/meta-sets/fonts", formData);
  },

  // 获取字体库状态
  getSubtitleFontMetaSetStats: (): Promise<FontMetaSetStats> =>
    http.get("/subtitle/meta-sets/stats") as Promise<FontMetaSetStats>,

  // 获取字体列表
  listFonts: (page: number, pageSize: number): Promise<Font[]> =>
    http.get("/subtitle/meta-sets/fonts", {
      params: { page, page_size: pageSize },
    }) as Promise<Font[]>,

  // 检查qBittorrent连通性
  checkQBittorrentConnection: (config: QBittorrentConfig): Promise<void> =>
    http.post("/downloader/qbittorrent/check", config) as Promise<void>,

  // 媒体库刮削配置
  getScraperConfig: (): Promise<ScraperConfig> =>
    http.get("/config/scraper") as Promise<ScraperConfig>,
  setScraperConfig: (config: ScraperConfig): Promise<void> =>
    http.put("/config/scraper", config) as Promise<void>,

  // 刮削任务
  listScraperTasks: (): Promise<ScraperTask[]> =>
    http.get("/scraper/tasks") as Promise<ScraperTask[]>,
  triggerScrapeTask: (id: number): Promise<void> =>
    http.post(`/scraper/tasks/${id}/scrape`) as Promise<void>,
  triggerScrapeAll: (): Promise<void> =>
    http.post("/scraper/tasks/scrape") as Promise<void>,

  washBangumis: (req: WashRunRequest): Promise<WashRunResponse> =>
    http.post("/bangumis/wash", req) as Promise<WashRunResponse>,
};
