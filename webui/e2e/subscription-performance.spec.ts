import { expect, test, type Page } from "@playwright/test";
import { seedAuthenticatedSession } from "./helpers/auth";

const group = {
  subscriptionID: "live", releaseGroup: "当前组", episodeTotalNum: 12,
  lastAirEpisode: 3, active: true, priority: 2,
};
const disabled = { ...group, subscriptionID: "old", releaseGroup: "旧组", active: false };
const show = {
  bangumiName: "下载测试", season: 1, posterURL: "/placeholder.svg",
  airWeekday: 3, releaseGroups: [group],
};

const activeMagnet = {
  taskID: "active", torrent: { name: "Sample Pack", hash: "abc", size: 65536 },
  status: "init success", downloadStatus: "downloading", downloadType: "tv",
  downloadSpeed: 1024, meta: { chineseName: "示例剧集", year: "2026", tmdbID: 0 },
  createdAt: "2026-12-01T00:00:00Z",
};

const groupDetail = {
  ...group, name: show.bangumiName, season: 1, posterURL: show.posterURL,
  includeRegs: [], excludeRegs: [], episodeOffset: 0, episodeLocation: "",
  rssLink: "https://example.test/rss", airWeekday: 3, genres: "", overview: "",
};

async function subscriptions(page: Page, multiple = false) {
  await seedAuthenticatedSession(page);
  const groups = multiple ? [group, disabled] : [group];
  await page.route("**/apis/v1/bangumis/base*", async route => {
    const active = new URL(route.request().url()).searchParams.get("active");
    await route.fulfill({ json: [{ ...show, releaseGroups: active ? [group] : groups }] });
  });
  await page.route("**/apis/v1/bangumis/cleanable*", route => route.fulfill({ json: [] }));
  await page.route("**/apis/v1/bangumis/live", route => route.fulfill({
    json: groupDetail,
  }));
  if (multiple) {
    await page.route("**/apis/v1/bangumis/old", route => route.fulfill({
      json: { ...groupDetail, ...disabled, overview: "另一组简介", year: "2026", genres: "冒险", episodeOffset: 5 },
    }));
    await page.route("**/apis/v1/bangumis/old/episodes*", route => route.fulfill({
      json: { ...show, releaseGroups: groups, duplicateEpisodeCount: 1, episodes: [] },
    }));
  }
  await page.route("**/apis/v1/bangumis/live/episodes*", route => route.fulfill({
    json: {
      ...show, releaseGroups: groups, duplicateEpisodeCount: multiple ? 1 : 0,
      episodes: multiple ? [{ episode: 3, season: 1, duplicated: true, files: [] }] : [],
    },
  }));
}

test("可清理标记未返回时即可操作海报、打开详情并轮询文件进度", async ({ page }) => {
  await subscriptions(page);
  let release!: () => void;
  const pending = new Promise<void>(resolve => { release = resolve; });
  await page.route("**/apis/v1/bangumis/cleanable*", async route => {
    await pending;
    await route.fulfill({ json: ["live"] });
  });
  let poll = 0;
  await page.route("**/apis/v1/bangumis/live/torrents*", route => route.fulfill({
    json: [{
      hash: "first", name: "Sample - 03.mkv", rssGUID: "第 3 集", status: "downloading",
      episode: 3, season: 1, downloadSpeed: ++poll === 1 ? 1024 : 2048,
      progress: 0.5, createdAt: "2026-12-01T00:00:00Z",
    }],
  }));
  await page.goto("/");
  const poster = page.getByRole("button", { name: "下载测试 第 1 季字幕组" });
  try {
    await poster.hover();
    await expect(poster).toHaveAttribute("aria-expanded", "true");
    await page.getByRole("button", { name: "当前组 (3/12)" }).click();
    await expect(page.getByRole("tab", { name: "配置信息" })).toBeVisible();
    await expect(page.getByRole("button", { name: "剧集管理" })).toHaveCount(0);
    await page.getByRole("tab", { name: "文件管理" }).click();
    await expect(page.getByText("S01E03", { exact: true })).toBeVisible();
    await expect(page.getByText("2.00 KiB/s")).toBeVisible();
  } finally {
    release();
  }
  await expect(page.getByText("可清理", { exact: true })).toBeVisible();
});

test("只看启用时，详情仍包含停用组和同季重复提示", async ({ page }) => {
  await subscriptions(page, true);
  await page.addInitScript(() => localStorage.setItem("subscription-show-active-only", "true"));
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await expect(page.getByRole("button", { name: "旧组 (3/12)" })).toBeVisible();
  await expect(page.getByLabel("存在重复单集")).toBeVisible();
  await page.getByRole("button", { name: /剧集管理/ }).click();
  await expect(page.getByText("仅看重复 (1)")).toBeVisible();
});

test("日志连续输入、变更级别和清空搜索后显示最新结果", async ({ page }) => {
  await seedAuthenticatedSession(page);
  await page.route("**/apis/v1/logs?*", async route => {
    const query = new URL(route.request().url()).searchParams;
    const level = query.get("level") || "info";
    const msg = level + "-" + (query.get("keyword") || "全部");
    await route.fulfill({ json: [{ ts: 1700000000, msg, level }] });
  });
  await page.goto("/logs");
  await expect(page.getByText("info-全部")).toBeVisible();
  const search = page.getByPlaceholder("搜索日志...");
  await search.pressSequentially("sample");
  await expect(page.getByText("info-sample")).toBeVisible();
  await page.getByRole("combobox").click();
  await page.getByRole("option", { name: "错误" }).click();
  await expect(page.getByText("error-sample")).toBeVisible();
  await search.clear();
  await expect(page.getByText("error-全部")).toBeVisible();
});

test("磁力任务轮询更新进度，点击任务后从详情加载文件", async ({ page }) => {
  await seedAuthenticatedSession(page);
  const task = activeMagnet;
  let progress = 0.25;
  await page.route("**/apis/v1/magnets?*", route => route.fulfill({
    json: { tasks: [{ ...task, progress }], total: 1 },
  }));
  await page.route("**/apis/v1/magnets/active", route => route.fulfill({
    json: {
      ...task, progress, mediaCandidates: ["Sample.03.mkv"],
      torrent: {
        ...task.torrent, files: [{
          fileName: "Sample.03.mkv", season: 1, episode: 3, download: true, media: true, linkFile: "",
        }],
      },
    },
  }));
  await page.goto("/download");
  await expect(page.getByText("25%", { exact: true })).toBeVisible();
  progress = 0.75;
  await expect(page.getByText("75%", { exact: true })).toBeVisible();
  await page.getByText("Sample Pack", { exact: true }).click();
  const detail = page.getByRole("dialog", { name: "磁力任务详情" });
  await expect(detail).toBeVisible();
  await expect(detail.getByText("Sample.03.mkv", { exact: true })).toBeVisible();
});
