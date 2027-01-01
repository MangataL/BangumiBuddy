// @vitest-environment jsdom
import { MemoryRouter } from "react-router-dom";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";

import subscriptionAPI, {
  type Bangumi,
  type BangumiBase,
  type BangumiEpisodesResp,
  TorrentStatusSet,
} from "@/api/subscription";
import SubscriptionManagement from "./subscription-management";
import { SubscriptionDetailDialog } from "./subscription-detail-dialog";

const bangumiWithDuplicates: BangumiBase = {
  bangumiName: "葬送的芙莉莲",
  season: 1,
  posterURL: "",
  airWeekday: 5,
  releaseGroups: [
    {
      subscriptionID: "sub-a",
      releaseGroup: "字幕组A",
      episodeTotalNum: 28,
      lastAirEpisode: 5,
      priority: 10,
      active: true,
    },
    {
      subscriptionID: "sub-b",
      releaseGroup: "字幕组B",
      episodeTotalNum: 28,
      lastAirEpisode: 5,
      priority: 5,
      active: true,
    },
  ],
};

const bangumiWithoutDuplicates: BangumiBase = {
  bangumiName: "迷宫饭",
  season: 1,
  posterURL: "",
  airWeekday: 4,
  releaseGroups: [
    {
      subscriptionID: "sub-c",
      releaseGroup: "字幕组A",
      episodeTotalNum: 24,
      lastAirEpisode: 5,
      priority: 10,
      active: true,
    },
  ],
};

const detailBangumi: Bangumi = {
  subscriptionID: "sub-b",
  name: "葬送的芙莉莲",
  rssLink: "https://example.test/rss",
  active: true,
  includeRegs: [],
  excludeRegs: [],
  priority: 5,
  episodeOffset: 0,
  season: 1,
  year: "2023",
  tmdbID: 209867,
  releaseGroup: "字幕组B",
  episodeLocation: "",
  posterURL: "",
  airWeekday: 5,
  episodeTotalNum: 28,
  lastAirEpisode: 5,
  backdropURL: "",
  overview: "",
  genres: "",
};

const episodesOverviewResp: BangumiEpisodesResp = {
  bangumiName: "葬送的芙莉莲",
  season: 1,
  releaseGroups: bangumiWithDuplicates.releaseGroups,
  duplicateEpisodeCount: 2,
  episodes: [
    {
      episode: 1,
      season: 1,
      duplicated: false,
      activeReleaseGroup: "字幕组A",
      files: [
        {
          subscriptionID: "sub-a",
          releaseGroup: "字幕组A",
          priority: 10,
          torrentHash: "hash-a-1",
          torrentName: "[A] Frieren - 01.mkv",
          rssGUID: "[A] Frieren - 01",
          collection: false,
          fileName: "[A] Frieren - 01.mkv",
          linkName: "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E01.mkv",
          torrentStatus: TorrentStatusSet.Transferred,
          effectiveStatus: "active",
          createdAt: "2026-01-01T00:00:00Z",
        },
      ],
    },
    {
      episode: 3,
      season: 1,
      duplicated: true,
      activeReleaseGroup: "字幕组A",
      files: [
        {
          subscriptionID: "sub-a",
          releaseGroup: "字幕组A",
          priority: 10,
          torrentHash: "hash-a-3",
          torrentName: "[A] Frieren - 03.mkv",
          rssGUID: "[A] Frieren - 03",
          collection: false,
          fileName: "[A] Frieren - 03.mkv",
          linkName: "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E03.mkv",
          torrentStatus: TorrentStatusSet.Transferred,
          effectiveStatus: "active",
          createdAt: "2026-01-01T00:00:00Z",
        },
        {
          subscriptionID: "sub-b",
          releaseGroup: "字幕组B",
          priority: 5,
          torrentHash: "hash-b-3",
          torrentName: "[B] Frieren - 03.mkv",
          rssGUID: "[B] Frieren - 03",
          collection: false,
          fileName: "[B] Frieren - 03.mkv",
          torrentStatus: TorrentStatusSet.Transferred,
          effectiveStatus: "superseded",
          createdAt: "2026-01-02T00:00:00Z",
        },
      ],
    },
    {
      episode: 5,
      season: 1,
      duplicated: true,
      activeReleaseGroup: "字幕组A",
      files: [
        {
          subscriptionID: "sub-a",
          releaseGroup: "字幕组A",
          priority: 10,
          torrentHash: "hash-a-5",
          torrentName: "[A] Frieren - 05.mkv",
          rssGUID: "[A] Frieren - 05",
          collection: false,
          fileName: "[A] Frieren - 05.mkv",
          linkName: "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E05.mkv",
          torrentStatus: TorrentStatusSet.Transferred,
          effectiveStatus: "active",
          createdAt: "2026-01-01T00:00:00Z",
        },
        {
          subscriptionID: "sub-b",
          releaseGroup: "字幕组B",
          priority: 5,
          torrentHash: "hash-b-pack",
          torrentName: "[B] Frieren 04-05",
          rssGUID: "[B] Frieren 04-05",
          collection: true,
          fileName: "[B] Frieren - 05.mkv",
          torrentStatus: TorrentStatusSet.Transferred,
          effectiveStatus: "superseded",
          createdAt: "2026-01-02T00:00:00Z",
        },
      ],
    },
  ],
};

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

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it("先显示订阅卡片，再按订阅 ID 补上可清理角标", async () => {
  const badges = Promise.withResolvers<string[]>();
  vi.spyOn(subscriptionAPI, "listCleanableSubscriptionIDs").mockReturnValue(badges.promise);
  vi.spyOn(subscriptionAPI, "listBangumisBase").mockResolvedValue([
    bangumiWithDuplicates,
    bangumiWithoutDuplicates,
  ]);

  render(
    <MemoryRouter>
      <SubscriptionManagement />
    </MemoryRouter>
  );

  await screen.findByText("葬送的芙莉莲");
  expect(screen.queryByText("可清理")).toBeNull();
  await act(async () => badges.resolve(["sub-b"]));
  expect(screen.getAllByText("可清理")).toHaveLength(1);
});

it("切换只看启用后忽略旧的角标请求，角标失败也保留卡片", async () => {
  const stale = Promise.withResolvers<string[]>();
  const badges = vi.spyOn(subscriptionAPI, "listCleanableSubscriptionIDs")
    .mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(["sub-c"])
    .mockRejectedValueOnce(new Error("查询失败"));
  vi.spyOn(subscriptionAPI, "listBangumisBase").mockResolvedValue([bangumiWithoutDuplicates]);
  render(
    <MemoryRouter>
      <SubscriptionManagement />
    </MemoryRouter>
  );
  await screen.findByText("迷宫饭");
  fireEvent.click(screen.getByText("只看启用"));
  await screen.findByText("可清理");
  expect(badges.mock.calls[0][1]?.aborted).toBe(true);
  expect(badges.mock.calls[1][0]).toEqual({ active: true });
  await act(async () => stale.resolve(["sub-a"]));
  expect(screen.getByText("可清理")).toBeTruthy();

  await act(async () => fireEvent.click(screen.getByText("只看启用")));
  expect(badges).toHaveBeenCalledTimes(3);
  expect(screen.getByText("迷宫饭")).toBeTruthy();
  expect(screen.queryByText("可清理")).toBeNull();
});

it("文件管理区分未生效状态并支持点击重复标签进入剧集总览矩阵", async () => {
  vi.spyOn(subscriptionAPI, "getBangumi").mockResolvedValue(detailBangumi);
  vi.spyOn(subscriptionAPI, "getBangumiEpisodes").mockResolvedValue(
    episodesOverviewResp
  );
  vi.spyOn(subscriptionAPI, "getBangumiTorrents").mockResolvedValue([
    {
      name: "[B] Frieren - 03.mkv",
      hash: "hash-b-3",
      status: TorrentStatusSet.Transferred,
      statusDetail: "",
      downloadSpeed: 0,
      progress: 1,
      rssGUID: "[B] Frieren - 03",
      createdAt: "2026-01-02T00:00:00Z",
      collection: false,
      season: 1,
      episode: 3,
      effectiveStatus: "superseded",
      activeReleaseGroup: "字幕组A",
      duplicated: true,
    },
  ]);

  render(
    <SubscriptionDetailDialog
      bangumi={bangumiWithDuplicates}
      selectedSubscriptionID="sub-b"
      onClose={() => {}}
    />
  );

  expect(
    await screen.findByRole("button", { name: /剧集管理/ })
  ).toBeTruthy();

  fireEvent.mouseDown(screen.getByRole("tab", { name: "文件管理" }), { button: 0 });

  expect(
    await screen.findByRole("button", {
      name: "未生效：已由 [字幕组A] 入库",
    })
  ).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "重复" }));

  expect(await screen.findByRole("table")).toBeTruthy();
  expect(screen.getByText("S01E01")).toBeTruthy();
  expect(screen.getByText("S01E03")).toBeTruthy();
  expect(screen.getByText("S01E05")).toBeTruthy();
  expect(screen.getByLabelText("字幕组A S01E03 生效")).toBeTruthy();
  expect(screen.getByLabelText("字幕组B S01E03 重复")).toBeTruthy();
});

it("剧集总览支持筛选重复、转移、合集删除保护以及按列头删除整个字幕组", async () => {
  vi.spyOn(subscriptionAPI, "getBangumi").mockResolvedValue(detailBangumi);
  const episodesSpy = vi
    .spyOn(subscriptionAPI, "getBangumiEpisodes")
    .mockResolvedValue(episodesOverviewResp);
  const transferSpy = vi
    .spyOn(subscriptionAPI, "transferTorrent")
    .mockResolvedValue();
  const deleteTorrentSpy = vi
    .spyOn(subscriptionAPI, "deleteTorrent")
    .mockResolvedValue();
  const deleteSubSpy = vi
    .spyOn(subscriptionAPI, "deleteSubscription")
    .mockResolvedValue();
  vi.spyOn(subscriptionAPI, "listBangumisBase").mockResolvedValue([
    {
      ...bangumiWithDuplicates,
      releaseGroups: [bangumiWithDuplicates.releaseGroups[0]],
    },
  ]);

  render(
    <SubscriptionDetailDialog
      bangumi={bangumiWithDuplicates}
      selectedSubscriptionID="sub-b"
      onClose={() => {}}
    />
  );

  fireEvent.click(await screen.findByRole("button", { name: /剧集管理/ }));
  await screen.findByRole("table");

  // 1. 切换仅看重复
  fireEvent.click(screen.getByRole("button", { name: "仅看重复 (2)" }));
  expect(screen.queryByText("S01E01")).toBeNull();
  expect(screen.getByText("S01E03")).toBeTruthy();
  expect(screen.getByText("S01E05")).toBeTruthy();

  // 2. 对未生效文件触发转移
  const transferBtn = screen.getByRole("button", {
    name: "转移 [B] Frieren - 03.mkv",
  });
  await act(async () => {
    fireEvent.click(transferBtn);
  });
  expect(transferSpy).toHaveBeenCalledWith("hash-b-3");

  // 3. 删除合集中的单集触发二次确认保护
  const packDeleteTrigger = screen.getByRole("button", {
    name: "删除 [B] Frieren - 05.mkv",
  });
  fireEvent.keyDown(packDeleteTrigger, { key: "Enter" });
  const deleteSourceOption = await screen.findByText("删除源文件与媒体库文件");
  fireEvent.click(deleteSourceOption);

  expect(await screen.findByText("确认删除合集种子")).toBeTruthy();
  expect(deleteTorrentSpy).not.toHaveBeenCalled();

  const alertDialog = screen.getByRole("alertdialog");
  await act(async () => {
    fireEvent.click(within(alertDialog).getByRole("button", { name: "确认删除" }));
  });
  expect(deleteTorrentSpy).toHaveBeenCalledWith("hash-b-pack", true);

  // 4. 按列头删除整个字幕组并勾选同时删除文件
  fireEvent.click(screen.getByRole("button", { name: "删除 字幕组B 订阅" }));
  const subDialog = await screen.findByRole("alertdialog");
  expect(within(subDialog).getByText("确认删除订阅")).toBeTruthy();
  fireEvent.click(within(subDialog).getByText("同时删除已下载的文件"));

  await act(async () => {
    fireEvent.click(within(subDialog).getByRole("button", { name: "确认删除" }));
  });

  expect(deleteSubSpy).toHaveBeenCalledWith("sub-b", true);
  // 只剩一个组后自动切回单组视图
  expect(screen.queryByRole("table")).toBeNull();
  expect(episodesSpy).toHaveBeenCalled();
});

it("同一字幕组分段订阅（如 1-12 集和 13-24 集）合并为一列，删除时按集数区间区分选择", async () => {
  const splitGroups = [
    {
      subscriptionID: "sub-a-1",
      releaseGroup: "字幕组A",
      episodeTotalNum: 24,
      lastAirEpisode: 12,
      episodeOffset: 0,
      priority: 10,
      active: true,
    },
    {
      subscriptionID: "sub-a-2",
      releaseGroup: "字幕组A",
      episodeTotalNum: 24,
      lastAirEpisode: 24,
      episodeOffset: 12,
      priority: 10,
      active: true,
    },
    {
      subscriptionID: "sub-b",
      releaseGroup: "字幕组B",
      episodeTotalNum: 24,
      lastAirEpisode: 13,
      episodeOffset: 0,
      priority: 5,
      active: true,
    },
  ];

  const splitBangumi: BangumiBase = {
    ...bangumiWithDuplicates,
    releaseGroups: splitGroups,
  };

  vi.spyOn(subscriptionAPI, "getBangumi").mockResolvedValue({
    ...detailBangumi,
    subscriptionID: "sub-a-1",
    releaseGroup: "字幕组A",
  });
  vi.spyOn(subscriptionAPI, "getBangumiEpisodes").mockResolvedValue({
    bangumiName: "葬送的芙莉莲",
    season: 1,
    releaseGroups: splitGroups,
    duplicateEpisodeCount: 1,
    episodes: [
      {
        episode: 1,
        season: 1,
        duplicated: false,
        activeReleaseGroup: "字幕组A",
        files: [
          {
            subscriptionID: "sub-a-1",
            releaseGroup: "字幕组A",
            priority: 10,
            torrentHash: "h-a-1",
            torrentName: "[A] 01.mkv",
            rssGUID: "[A] 01",
            collection: false,
            fileName: "[A] 01.mkv",
            torrentStatus: TorrentStatusSet.Transferred,
            effectiveStatus: "active",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      },
      {
        episode: 12,
        season: 1,
        duplicated: false,
        activeReleaseGroup: "字幕组A",
        files: [
          {
            subscriptionID: "sub-a-1",
            releaseGroup: "字幕组A",
            priority: 10,
            torrentHash: "h-a-12",
            torrentName: "[A] 12.mkv",
            rssGUID: "[A] 12",
            collection: false,
            fileName: "[A] 12.mkv",
            torrentStatus: TorrentStatusSet.Transferred,
            effectiveStatus: "active",
            createdAt: "2026-01-02T00:00:00Z",
          },
        ],
      },
      {
        episode: 13,
        season: 1,
        duplicated: true,
        activeReleaseGroup: "字幕组A",
        files: [
          {
            subscriptionID: "sub-a-2",
            releaseGroup: "字幕组A",
            priority: 10,
            torrentHash: "h-a-13",
            torrentName: "[A] S2-01.mkv",
            rssGUID: "[A] S2-01",
            collection: false,
            fileName: "[A] S2-01.mkv",
            torrentStatus: TorrentStatusSet.Transferred,
            effectiveStatus: "active",
            createdAt: "2026-01-03T00:00:00Z",
          },
          {
            subscriptionID: "sub-b",
            releaseGroup: "字幕组B",
            priority: 5,
            torrentHash: "h-b-13",
            torrentName: "[B] 13.mkv",
            rssGUID: "[B] 13",
            collection: false,
            fileName: "[B] 13.mkv",
            torrentStatus: TorrentStatusSet.Transferred,
            effectiveStatus: "superseded",
            createdAt: "2026-01-03T01:00:00Z",
          },
        ],
      },
      {
        episode: 24,
        season: 1,
        duplicated: false,
        activeReleaseGroup: "字幕组A",
        files: [
          {
            subscriptionID: "sub-a-2",
            releaseGroup: "字幕组A",
            priority: 10,
            torrentHash: "h-a-24",
            torrentName: "[A] S2-12.mkv",
            rssGUID: "[A] S2-12",
            collection: false,
            fileName: "[A] S2-12.mkv",
            torrentStatus: TorrentStatusSet.Transferred,
            effectiveStatus: "active",
            createdAt: "2026-01-04T00:00:00Z",
          },
        ],
      },
    ],
  });
  const deleteSubSpy = vi
    .spyOn(subscriptionAPI, "deleteSubscription")
    .mockResolvedValue();
  vi.spyOn(subscriptionAPI, "listBangumisBase").mockResolvedValue([
    {
      ...splitBangumi,
      releaseGroups: [splitGroups[0], splitGroups[2]],
    },
  ]);

  render(
    <SubscriptionDetailDialog
      bangumi={splitBangumi}
      selectedSubscriptionID="sub-a-1"
      onClose={() => {}}
    />
  );

  fireEvent.click(await screen.findByRole("button", { name: /剧集管理/ }));
  const table = await screen.findByRole("table");

  // 表头仅 3 列：集数 + 字幕组A（合并2个订阅）+ 字幕组B
  const headers = within(table).getAllByRole("columnheader");
  expect(headers).toHaveLength(3);
  expect(within(headers[1]).getByText("2个订阅")).toBeTruthy();
  expect(within(headers[1]).getByText("优先级:10")).toBeTruthy();

  // 1-12 与 13-24 都在同一列中正常呈现
  expect(screen.getByLabelText("字幕组A S01E01 生效")).toBeTruthy();
  expect(screen.getByLabelText("字幕组A S01E12 生效")).toBeTruthy();
  expect(screen.getByLabelText("字幕组A S01E13 生效")).toBeTruthy();
  expect(screen.getByLabelText("字幕组A S01E24 生效")).toBeTruthy();
  expect(screen.getByLabelText("字幕组B S01E13 重复")).toBeTruthy();

  // 点击字幕组A 列头删除按钮，弹出按集数区间区分的菜单
  const deleteGroupABtn = within(headers[1]).getByRole("button", {
    name: "删除 字幕组A 订阅",
  });
  fireEvent.keyDown(deleteGroupABtn, { key: "Enter" });
  expect(await screen.findByText("删除 E01-E12 · 优先级:10")).toBeTruthy();
  const deletePart2 = await screen.findByText("删除 E13-E24 · 优先级:10");
  fireEvent.click(deletePart2);

  const subDialog = await screen.findByRole("alertdialog");
  expect(within(subDialog).getByText("字幕组A (E13-E24)")).toBeTruthy();
  await act(async () => {
    fireEvent.click(within(subDialog).getByRole("button", { name: "确认删除" }));
  });
  expect(deleteSubSpy).toHaveBeenCalledWith("sub-a-2", false);
});
