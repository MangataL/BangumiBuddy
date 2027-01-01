// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { toast as sonnerToast } from "sonner";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { upgradeAPI, type UpgradeStatus } from "@/api/upgrade";

import {
  configAPI,
  DEFAULT_WASH_CONFIG,
  normalizeNoticeConfig,
  type NoticeConfig,
  type SubscriptionConfig,
  type WashConfig,
  type WashRunResponse,
} from "@/api/config";
import { TouchProvider } from "@/components/common/touch-provider";
import { UpgradeDialog } from "@/components/layouts/version-updates";
import SettingsCenter from "./settings-center";
import { WashSettingsSection } from "./wash-settings-section";
import { validateCronExpression } from "@/utils/cron";
import { formatDate } from "@/utils/time";

beforeAll(() => {
  Element.prototype.scrollIntoView = () => {};
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
  );
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function mockSettingsAPI(overrides?: {
  subscription?: SubscriptionConfig;
  wash?: Partial<WashConfig>;
  notice?: Omit<NoticeConfig, "noticePoints"> & {
    noticePoints: Partial<NoticeConfig["noticePoints"]>;
  };
}) {
  const defaultSubscription: SubscriptionConfig = {
    rssCheckInterval: 30,
    includeRegs: [],
    excludeRegs: [],
    autoStop: true,
  };

  const defaultWash: WashConfig = {
    enablePriorityEpisodeWash: false,
    enableScheduledGroupWash: false,
    scheduledWashCron: "0 4 * * *",
    enableSameGroupVersionWash: false,
  };

  const defaultNotice: NoticeConfig = {
    enabled: true,
    type: "telegram",
    telegram: {
      token: "123456:ABC-DEF",
      chatID: 10001,
    },
    email: {
      host: "",
      username: "",
      password: "",
      from: "",
      to: [],
      ssl: true,
    },
    bark: {
      serverPath: "",
      sound: "",
      interruption: "active",
      autoSave: true,
    },
    noticePoints: {
      subscriptionUpdated: true,
      downloaded: true,
      transferred: true,
      washed: true,
      versionUpdated: true,
      error: true,
    },
  };

  const subResp = overrides?.subscription ?? defaultSubscription;
  const washResp = (overrides?.wash ?? defaultWash) as WashConfig;
  const noticeResp = (overrides?.notice ?? defaultNotice) as NoticeConfig;

  vi.spyOn(configAPI, "getDownloaderConfig").mockResolvedValue({
    downloadType: "qbittorrent",
    qbittorrent: {
      host: "http://localhost:8080",
      username: "admin",
      password: "secret",
    },
  });
  vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
    tvSavePath: "/downloads/tv",
    movieSavePath: "/downloads/movie",
  });
  vi.spyOn(configAPI, "getTMDBConfig").mockResolvedValue({
    tmdbToken: "token",
    alternateURL: false,
  });
  const getScraperSpy = vi
    .spyOn(configAPI, "getScraperConfig")
    .mockResolvedValue({ enable: false, checkCron: "" });
  const setScraperSpy = vi
    .spyOn(configAPI, "setScraperConfig")
    .mockResolvedValue();
  vi.spyOn(configAPI, "setTMDBConfig").mockResolvedValue();
  const getSubscriptionSpy = vi
    .spyOn(configAPI, "getSubscriptionConfig")
    .mockResolvedValue(subResp);
  const setSubscriptionSpy = vi
    .spyOn(configAPI, "setSubscriptionConfig")
    .mockResolvedValue();
  const getWashSpy = vi
    .spyOn(configAPI, "getWashConfig")
    .mockResolvedValue(washResp);
  const setWashSpy = vi
    .spyOn(configAPI, "setWashConfig")
    .mockResolvedValue();
  vi.spyOn(configAPI, "getDiscoveryConfig").mockResolvedValue({
    mikanHost: "mikanani.me",
  });
  vi.spyOn(configAPI, "getNetworkConfig").mockResolvedValue({
    proxyEnabled: false,
    proxyType: "http",
    proxyHost: "",
    proxyPort: 0,
  });
  vi.spyOn(configAPI, "getTransferConfig").mockResolvedValue({
    interval: 15,
    tvPath: "/media/tv",
    tvFormat: "{name}/Season {season}/{name} {season_episode}",
    transferType: "hardlink",
    subtitleRename: {
      enabled: false,
      simpleChineseExts: [],
      simpleChineseRenameExt: ".zh",
      traditionalChineseExts: [],
      traditionalChineseRenameExt: ".zh-hant",
    },
    moviePath: "/media/movie",
    movieFormat: "{name}/{name} {year}",
    enableSubtitleSubset: false,
    ignoreSubsetError: false,
  });
  const getNoticeSpy = vi
    .spyOn(configAPI, "getNoticeConfig")
    .mockResolvedValue(noticeResp);
  const setNoticeSpy = vi
    .spyOn(configAPI, "setNoticeConfig")
    .mockResolvedValue();
  vi.spyOn(configAPI, "getSubtitleFontMetaSetStats").mockResolvedValue({
    total: 0,
    initDone: false,
    needsRebuild: false,
  });

  return {
    getScraperSpy,
    setScraperSpy,
    getSubscriptionSpy,
    setSubscriptionSpy,
    getWashSpy,
    setWashSpy,
    getNoticeSpy,
    setNoticeSpy,
  };
}

function renderSettings(path = "/settings") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <MemoryRouter initialEntries={[path]}>
      <QueryClientProvider client={client}><SettingsCenter /></QueryClientProvider>
    </MemoryRouter>
  );
}

function activateTab(tabName: string) {
  const trigger = screen.getByRole("tab", { name: tabName });
  fireEvent.mouseDown(trigger, { button: 0 });
  fireEvent.click(trigger);
}

describe("validateCronExpression", () => {
  it("校验标准 5 段 Cron 表达式并在开启时要求非空", () => {
    expect(validateCronExpression("0 4 * * *", true)).toBe("");
    expect(validateCronExpression("30 5 * * 0", true)).toBe("");
    expect(validateCronExpression("0 */6 * * *", false)).toBe("");
    expect(validateCronExpression("", false)).toBe("");
    expect(validateCronExpression("", true)).not.toBe("");
    expect(validateCronExpression("04:00", true)).not.toBe("");
    expect(validateCronExpression("60 4 * * *", true)).not.toBe("");
    expect(validateCronExpression("0 24 * * *", true)).not.toBe("");
    expect(validateCronExpression("bad", false)).not.toBe("");
  });
});

describe("元数据设置中的媒体库元数据补全", () => {
  it("开启后展示 Cron 检查时间，非法值禁用保存，合法值与 TMDB 配置一起保存", async () => {
    const { getScraperSpy, setScraperSpy } = mockSettingsAPI();

    renderSettings();
    await waitFor(() => expect(getScraperSpy).toHaveBeenCalledTimes(1));

    activateTab("元数据设置");

    const enableSwitch = await screen.findByRole("switch", {
      name: "缺失元数据补全",
    });
    expect(screen.queryByLabelText("检查时间")).toBeNull();

    fireEvent.click(enableSwitch);
    const cronInput = screen.getByLabelText("检查时间") as HTMLInputElement;
    expect(cronInput.value).toBe("0 1 * * *");
    expect(
      screen.getByRole("button", { name: "待补全任务" })
    ).toBeTruthy();

    const saveButton = screen.getByRole("button", {
      name: "保存元数据设置",
    }) as HTMLButtonElement;
    fireEvent.change(cronInput, { target: { value: "04:00" } });
    expect(saveButton.disabled).toBe(true);

    fireEvent.change(cronInput, { target: { value: "30 3 * * *" } });
    expect(saveButton.disabled).toBe(false);

    getScraperSpy.mockResolvedValueOnce({ enable: true, checkCron: "30 3 * * *" });
    await act(async () => {
      fireEvent.click(saveButton);
    });

    expect(setScraperSpy).toHaveBeenCalledWith({
      enable: true,
      checkCron: "30 3 * * *",
    });
    expect(configAPI.setTMDBConfig).toHaveBeenCalledWith({
      tmdbToken: "token",
      alternateURL: false,
    });
  });
});

it("说明已读后仍可从顶部更新弹窗定位旧检查时间，保存后刷新待办", async () => {
  const { getScraperSpy, setScraperSpy } = mockSettingsAPI();
  getScraperSpy.mockResolvedValue({ enable: true, checkCron: "0 1 * * *" });
  const data: UpgradeStatus = {
    currentVersion: "v1.2.6",
    releases: [{ version: "v1.2.6", features: ["支持 Cron 检查时间"], unread: false }],
    pendingActions: [{ kind: "scraper-check-cron", previousIntervalHours: 8, checkCron: "0 1 * * *" }],
  };
  vi.spyOn(upgradeAPI, "get").mockResolvedValue(data);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <MemoryRouter initialEntries={["/settings"]}>
      <QueryClientProvider client={client}>
        <header><UpgradeDialog /></header>
        <SettingsCenter />
      </QueryClientProvider>
    </MemoryRouter>
  );
  expect(screen.queryByRole("tab", { name: "版本与更新" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "版本与更新" }));
  expect(await screen.findByText("支持 Cron 检查时间")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "标记为已读" })).toBeNull();
  fireEvent.click(screen.getByRole("link", { name: "设置检查时间" }));
  const input = await screen.findByLabelText("检查时间");
  await waitFor(() => expect(document.activeElement).toBe(input));
  fireEvent.change(input, { target: { value: "0 7 * * *" } });
  vi.mocked(upgradeAPI.get).mockResolvedValue({ ...data, pendingActions: [] });
  fireEvent.click(screen.getByRole("button", { name: "保存元数据设置" }));
  await waitFor(() => expect(setScraperSpy).toHaveBeenCalledWith({ enable: true, checkCron: "0 7 * * *" }));
  fireEvent.click(screen.getByRole("button", { name: "版本与更新" }));
  await screen.findByRole("dialog", { name: "版本更新" });
  await waitFor(() => expect(screen.queryByRole("link", { name: "设置检查时间" })).toBeNull());
  expect(screen.getByText("支持 Cron 检查时间")).toBeTruthy();
});

describe("自动洗版设置与手动洗版弹窗", () => {
  it("订阅页展示三个洗版开关、按需展开 Cron 组件（预设+五段联动+预览）并校验保存完整 wash 配置", async () => {
    const {
      getSubscriptionSpy,
      setSubscriptionSpy,
      getWashSpy,
      setWashSpy,
    } = mockSettingsAPI({
      subscription: {
        rssCheckInterval: 30,
        includeRegs: ["1080p"],
        excludeRegs: ["720p"],
        autoStop: true,
      },
      wash: {},
    });

    renderSettings();
    await waitFor(() => expect(getSubscriptionSpy).toHaveBeenCalledTimes(1));

    activateTab("订阅设置");

    const prioritySwitch = await screen.findByRole("switch", {
      name: "单集优先级清理",
    });
    const scheduledSwitch = screen.getByRole("switch", {
      name: "完结时清理无用订阅",
    });
    const sameGroupSwitch = screen.getByRole("switch", {
      name: "同订阅重复资源清理",
    });

    expect(prioritySwitch.getAttribute("aria-checked")).toBe("false");
    expect(scheduledSwitch.getAttribute("aria-checked")).toBe("false");
    expect(sameGroupSwitch.getAttribute("aria-checked")).toBe("false");
    expect(screen.queryByLabelText("定时规则")).toBeNull();

    fireEvent.click(scheduledSwitch);
    const cronInput = screen.getByLabelText("定时规则") as HTMLInputElement;
    expect(cronInput.value).toBe("0 4 * * *");
    expect(screen.getByText("每天 04:00 执行")).toBeTruthy();
    expect(screen.getByText("接下来 3 次执行：")).toBeTruthy();

    fireEvent.change(cronInput, { target: { value: "" } });
    expect(
      screen.getByText("请填写定时执行 Cron 表达式（如 0 4 * * * 表示每天 04:00）")
    ).toBeTruthy();
    const saveButton = screen.getByRole("button", {
      name: "保存订阅设置",
    }) as HTMLButtonElement;
    expect(saveButton.disabled).toBe(true);

    // 点击常用预设快速填入
    fireEvent.click(screen.getByRole("button", { name: "每周日 04:00" }));
    expect(cronInput.value).toBe("0 4 * * 0");
    expect(screen.getByText("每周日 04:00 执行")).toBeTruthy();
    expect(saveButton.disabled).toBe(false);

    // 通过 5 段引导框修改分钟与小时，验证双向同步
    fireEvent.change(screen.getByLabelText("Cron 分钟"), {
      target: { value: "30" },
    });
    fireEvent.change(screen.getByLabelText("Cron 小时"), {
      target: { value: "5" },
    });
    expect(cronInput.value).toBe("30 5 * * 0");
    expect(screen.getByText("每周日 05:30 执行")).toBeTruthy();

    fireEvent.click(prioritySwitch);
    fireEvent.click(sameGroupSwitch);

    const savedSubscriptionPayload: SubscriptionConfig = {
      rssCheckInterval: 30,
      includeRegs: ["1080p"],
      excludeRegs: ["720p"],
      autoStop: true,
    };
    const savedWashPayload: WashConfig = {
      enablePriorityEpisodeWash: true,
      enableScheduledGroupWash: true,
      scheduledWashCron: "30 5 * * 0",
      enableSameGroupVersionWash: true,
    };
    getSubscriptionSpy.mockResolvedValueOnce(savedSubscriptionPayload);
    getWashSpy.mockResolvedValueOnce(savedWashPayload);

    await act(async () => {
      fireEvent.click(saveButton);
    });

    expect(setSubscriptionSpy).toHaveBeenCalledWith(savedSubscriptionPayload);
    expect(setWashSpy).toHaveBeenCalledWith(savedWashPayload);
  });

  it("定时开关关闭时也可点击「立即洗版」，预览并锁定订阅 ID 执行整组洗版", async () => {
    const { getSubscriptionSpy } = mockSettingsAPI();
    const errorToastSpy = vi.spyOn(sonnerToast, "error");
    vi.spyOn(configAPI, "washBangumis")
      .mockResolvedValueOnce({
        mode: "scheduled_group",
        dryRun: true,
        subscriptionTargets: [
          {
            subscriptionID: "sub-low-1",
            bangumiName: "弹珠汽水瓶里的千岁同学",
            season: 1,
            releaseGroup: "ANi",
            priority: 1,
            torrentCount: 1,
            torrentNames: ["[ANi] 千岁同学 - 13.mkv"],
            activeGroups: ["LoliHouse (优先级:2)"],
            reason: "同季全部订阅已完结且无生效文件，生效字幕组：LoliHouse (优先级:2)",
          },
          {
            subscriptionID: "sub-low-2",
            bangumiName: "弹珠汽水瓶里的千岁同学",
            season: 1,
            releaseGroup: "ANi",
            priority: 1,
            torrentCount: 1,
            torrentNames: ["[ANi] 千岁同学 - 20.mkv"],
            activeGroups: ["LoliHouse (优先级:2)"],
            reason:
              "同季全部订阅已完结且无生效文件，生效字幕组：LoliHouse (优先级:2)",
          },
        ],
        torrentTargets: [],
        deletedSubscriptions: 0,
        deletedTorrents: 0,
        skippedCount: 0,
        failures: [],
      })
      .mockResolvedValueOnce({
        mode: "scheduled_group",
        dryRun: false,
        subscriptionTargets: [],
        torrentTargets: [],
        deletedSubscriptions: 2,
        deletedTorrents: 2,
        skippedCount: 0,
        failures: [],
      });

    renderSettings();
    await waitFor(() => expect(getSubscriptionSpy).toHaveBeenCalledTimes(1));

    activateTab("订阅设置");

    const scheduledSwitch = await screen.findByRole("switch", {
      name: "完结时清理无用订阅",
    });
    expect(scheduledSwitch.getAttribute("aria-checked")).toBe("false");

    const executeBtn = screen.getByRole("button", {
      name: "执行完结时清理无用订阅",
    });
    expect(executeBtn.textContent?.trim()).toBe("执行");

    await act(async () => {
      fireEvent.click(executeBtn);
    });

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("完结时清理无用订阅预览")).toBeTruthy();
    expect(within(dialog).getByText("将删除 2 个订阅")).toBeTruthy();
    expect(within(dialog).getByText("[ANi] 千岁同学 - 13.mkv")).toBeTruthy();
    expect(within(dialog).getByText("[ANi] 千岁同学 - 20.mkv")).toBeTruthy();
    expect(within(dialog).getAllByText("ANi · 优先级:1")).toHaveLength(2);
    expect(within(dialog).getAllByText("含 1 个种子")).toHaveLength(2);
    expect(
      within(dialog).getAllByText("媒体库保留：LoliHouse (优先级:2)")
    ).toHaveLength(2);
    expect(within(dialog).queryByText(/同季全部订阅已完结且无生效文件/)).toBeNull();

    expect(configAPI.washBangumis).toHaveBeenNthCalledWith(1, {
      mode: "scheduled_group",
      dryRun: true,
    });

    await act(async () => {
      fireEvent.click(
        within(dialog).getByRole("button", { name: "确认执行洗版" })
      );
    });

    expect(configAPI.washBangumis).toHaveBeenNthCalledWith(2, {
      mode: "scheduled_group",
      dryRun: false,
      targetSubscriptionIDs: ["sub-low-1", "sub-low-2"],
    });
    expect(errorToastSpy).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("点击「立即清理重复资源」展示待删和保留资源及时间依据，并锁定 targetHashes 执行", async () => {
    const { getSubscriptionSpy } = mockSettingsAPI();
    const errorToastSpy = vi.spyOn(sonnerToast, "error");
    const previewResp: WashRunResponse = {
      mode: "same_group_version",
      dryRun: true,
      subscriptionTargets: [],
      torrentTargets: [
        {
          hash: "hash-old-v1",
          subscriptionID: "sub-ani",
          bangumiName: "葬送的芙莉莲",
          season: 1,
          releaseGroup: "ANi",
          priority: 10,
          torrentName: "[ANi] Frieren - 01 [1080P].mkv",
          rssGUID: "guid-old-1",
          episodes: [1],
          collection: false,
          timeBasis: "rss_published_at",
          oldTime: "2026-01-01T12:00:00Z",
          replacedByHash: "hash-new-v2",
          replacedByName: "[ANi] Frieren - 01v2 [1080P].mkv",
          replacedByGroup: "ANi",
          replacedByTime: "2026-01-02T12:00:00Z",
          reason: "已被同订阅更新版本([ANi] Frieren - 01v2 [1080P].mkv)覆盖",
        },
        {
          hash: "hash-old-pack",
          subscriptionID: "sub-loli",
          bangumiName: "迷宫饭",
          season: 1,
          releaseGroup: "LoliHouse",
          priority: 10,
          torrentName: "[LoliHouse] Dungeon Meshi 01-12 [WebRip]",
          rssGUID: "guid-old-pack",
          episodes: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12],
          collection: true,
          timeBasis: "created_at",
          oldTime: "2026-02-01T08:00:00Z",
          replacedByHash: "hash-new-pack",
          replacedByName: "[LoliHouse] Dungeon Meshi 01-12 [BDRip]",
          replacedByGroup: "LoliHouse",
          replacedByTime: "2026-03-01T08:00:00Z",
          reason:
            "已被同订阅更新版本([LoliHouse] Dungeon Meshi 01-12 [BDRip])覆盖",
        },
      ],
      deletedSubscriptions: 0,
      deletedTorrents: 0,
      skippedCount: 0,
      failures: [],
    };

    vi.spyOn(configAPI, "washBangumis")
      .mockResolvedValueOnce(previewResp)
      .mockResolvedValueOnce({
        mode: "same_group_version",
        dryRun: false,
        subscriptionTargets: [],
        torrentTargets: [],
        deletedSubscriptions: 0,
        deletedTorrents: 1,
        skippedCount: 0,
        failures: [
          {
            targetID: "hash-old-pack",
            name: "[LoliHouse] Dungeon Meshi 01-12 [WebRip]",
            error: "连接下载器超时",
          },
        ],
      });

    renderSettings();
    await waitFor(() => expect(getSubscriptionSpy).toHaveBeenCalledTimes(1));

    activateTab("订阅设置");

    const executeBtn = await screen.findByRole("button", {
      name: "执行同订阅重复资源清理",
    });
    expect(executeBtn.textContent?.trim()).toBe("执行");

    await act(async () => {
      fireEvent.click(executeBtn);
    });

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("同订阅重复资源清理预览")).toBeTruthy();
    expect(within(dialog).getByText("将删除 2 个重复种子")).toBeTruthy();
    expect(within(dialog).getByText("E01")).toBeTruthy();
    expect(within(dialog).getByText("E01-E12")).toBeTruthy();
    expect(within(dialog).getByText("合集")).toBeTruthy();
    expect(within(dialog).getByText("RSS 发布时间")).toBeTruthy();
    expect(within(dialog).getByText("创建时间")).toBeTruthy();
    expect(
      within(dialog).getByText("[ANi] Frieren - 01 [1080P].mkv")
    ).toBeTruthy();
    expect(
      within(dialog).getByText("[ANi] Frieren - 01v2 [1080P].mkv")
    ).toBeTruthy();
    expect(
      within(dialog).getByText("[LoliHouse] Dungeon Meshi 01-12 [BDRip]")
    ).toBeTruthy();
    expect(
      within(dialog).getByText(formatDate("2026-01-01T12:00:00Z"))
    ).toBeTruthy();
    expect(
      within(dialog).getByText(formatDate("2026-01-02T12:00:00Z"))
    ).toBeTruthy();

    expect(configAPI.washBangumis).toHaveBeenNthCalledWith(1, {
      mode: "same_group_version",
      dryRun: true,
    });

    await act(async () => {
      fireEvent.click(
        within(dialog).getByRole("button", { name: "确认执行洗版" })
      );
    });

    expect(configAPI.washBangumis).toHaveBeenNthCalledWith(2, {
      mode: "same_group_version",
      dryRun: false,
      targetHashes: ["hash-old-v1", "hash-old-pack"],
    });
    expect(errorToastSpy).toHaveBeenCalledWith(
      "洗版执行存在失败",
      expect.objectContaining({
        description: expect.stringContaining("连接下载器超时"),
      })
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("空预览展示「当前没有符合洗版条件的资源」且不显示确认执行按钮", async () => {
    const { getSubscriptionSpy } = mockSettingsAPI();
    vi.spyOn(configAPI, "washBangumis").mockResolvedValueOnce({
      mode: "scheduled_group",
      dryRun: true,
      subscriptionTargets: [],
      torrentTargets: [],
      deletedSubscriptions: 0,
      deletedTorrents: 0,
      skippedCount: 0,
      failures: [],
    });

    renderSettings();
    await waitFor(() => expect(getSubscriptionSpy).toHaveBeenCalledTimes(1));

    activateTab("订阅设置");

    await act(async () => {
      fireEvent.click(
        await screen.findByRole("button", { name: "执行完结时清理无用订阅" })
      );
    });

    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText("当前没有符合洗版条件的资源")
    ).toBeTruthy();
    expect(
      within(dialog).queryByRole("button", { name: "确认执行洗版" })
    ).toBeNull();
    expect(within(dialog).getByRole("button", { name: "关闭" })).toBeTruthy();
  });

  it("三个洗版选项在桌面与移动端均展示对应的 tooltip 说明", async () => {
    const items = [
      {
        label: "单集优先级清理",
        description: "高优先级单集入库时会删除低优先级种子与文件",
      },
      {
        label: "完结时清理无用订阅",
        description:
          "同季订阅均已停止且媒体库有可用文件时，清理没有入库记录的订阅。只要订阅中还有种子没经过转移处理，本轮就会跳过该订阅。建议同时开启「自动停止订阅」。",
      },
      {
        label: "同订阅重复资源清理",
        description:
          "同一个订阅中的同一集只保留最后发布的一个版本（不区分简中繁中等语言）",
      },
    ];

    for (const width of [1024, 390]) {
      Object.defineProperty(window, "innerWidth", {
        writable: true,
        configurable: true,
        value: width,
      });

      for (const item of items) {
        const updateConfig = vi.fn();
        render(
          <TouchProvider>
            <WashSettingsSection
              washConfig={DEFAULT_WASH_CONFIG}
              scheduledWashCronError=""
              onUpdateWashConfig={updateConfig}
            />
          </TouchProvider>
        );

        const trigger = screen.getByRole("button", {
          name: `${item.label}说明`,
        });
        if (width < 768) {
          fireEvent.click(trigger);
          expect((await screen.findByRole("dialog")).textContent).toContain(
            item.description
          );
        } else {
          act(() => trigger.focus());
          expect((await screen.findByRole("tooltip")).textContent).toBe(
            item.description
          );
        }
        expect(updateConfig).not.toHaveBeenCalled();
        cleanup();
      }
    }
  });

  it("通知页支持「自动洗版」事件开关，缺失时默认开启并正确保存", async () => {
    const { getNoticeSpy, setNoticeSpy } = mockSettingsAPI({
      notice: {
        enabled: true,
        type: "telegram",
        telegram: {
          token: "123456:ABC-DEF",
          chatID: 10001,
        },
        email: {
          host: "",
          username: "",
          password: "",
          from: "",
          to: [],
          ssl: true,
        },
        bark: {
          serverPath: "",
          sound: "",
          interruption: "active",
          autoSave: true,
        },
        noticePoints: {
          subscriptionUpdated: true,
          downloaded: false,
          transferred: true,
          error: true,
        },
      },
    });

    renderSettings();
    await waitFor(() => expect(getNoticeSpy).toHaveBeenCalledTimes(1));

    activateTab("通知设置");

    const washedSwitch = await screen.findByRole("switch", {
      name: "自动洗版",
    });
    expect(washedSwitch.getAttribute("aria-checked")).toBe("true");

    const versionSwitch = screen.getByRole("switch", { name: "版本更新" });
    expect(versionSwitch.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(versionSwitch);
    fireEvent.click(washedSwitch);
    expect(washedSwitch.getAttribute("aria-checked")).toBe("false");

    getNoticeSpy.mockResolvedValueOnce({
      enabled: true,
      type: "telegram",
      telegram: {
        token: "123456:ABC-DEF",
        chatID: 10001,
      },
      email: {
        host: "",
        username: "",
        password: "",
        from: "",
        to: [],
        ssl: true,
      },
      bark: {
        serverPath: "",
        sound: "",
        interruption: "active",
        autoSave: true,
      },
      noticePoints: {
        subscriptionUpdated: true,
        downloaded: false,
        transferred: true,
        washed: false,
        versionUpdated: false,
        error: true,
      },
    });

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存通知设置" }));
    });

    expect(setNoticeSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        noticePoints: expect.objectContaining({
          subscriptionUpdated: true,
          downloaded: false,
          transferred: true,
          washed: false,
          versionUpdated: false,
          error: true,
        }),
      })
    );
  });

  it("旧版通知配置缺失字段时与后端默认值保持一致（订阅更新与下载默认关闭，洗版默认开启）", async () => {
    const normalized = normalizeNoticeConfig({
      enabled: true,
      type: "telegram",
      telegram: { token: "123456:ABC-DEF", chatID: 10001 },
      email: {
        host: "",
        username: "",
        password: "",
        from: "",
        to: [],
        ssl: true,
      },
      bark: {
        serverPath: "",
        sound: "",
        interruption: "active",
        autoSave: true,
      },
      noticePoints: {
        transferred: true,
        error: true,
      },
    });
    expect(normalized.noticePoints).toEqual({
      subscriptionUpdated: false,
      downloaded: false,
      transferred: true,
      washed: true,
      versionUpdated: true,
      error: true,
    });

    const { getNoticeSpy } = mockSettingsAPI({
      notice: {
        enabled: true,
        type: "telegram",
        telegram: { token: "123456:ABC-DEF", chatID: 10001 },
        email: {
          host: "",
          username: "",
          password: "",
          from: "",
          to: [],
          ssl: true,
        },
        bark: {
          serverPath: "",
          sound: "",
          interruption: "active",
          autoSave: true,
        },
        noticePoints: {
          transferred: true,
          error: true,
        },
      },
    });

    renderSettings();
    await waitFor(() => expect(getNoticeSpy).toHaveBeenCalledTimes(1));

    activateTab("通知设置");

    const subUpdatedSwitch = await screen.findByRole("switch", {
      name: "番剧更新",
    });
    const downloadedSwitch = screen.getByRole("switch", { name: "下载完成" });
    const transferredSwitch = screen.getByRole("switch", {
      name: "转移媒体库",
    });
    const washedSwitch = screen.getByRole("switch", { name: "自动洗版" });
    const errorSwitch = screen.getByRole("switch", { name: "异常通知" });

    expect(subUpdatedSwitch.getAttribute("aria-checked")).toBe("false");
    expect(downloadedSwitch.getAttribute("aria-checked")).toBe("false");
    expect(transferredSwitch.getAttribute("aria-checked")).toBe("true");
    expect(washedSwitch.getAttribute("aria-checked")).toBe("true");
    expect(errorSwitch.getAttribute("aria-checked")).toBe("true");
  });
});
