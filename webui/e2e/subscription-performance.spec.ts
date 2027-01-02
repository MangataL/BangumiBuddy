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
  const overviews: string[] = [];
  page.on("request", request => {
    if (new URL(request.url()).pathname.endsWith("/live/episodes")) overviews.push(request.url());
  });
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
    expect(overviews).toHaveLength(0);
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
  const keywords: string[] = [];
  page.on("request", request => {
    const url = new URL(request.url());
    if (url.pathname.endsWith("/logs")) keywords.push(url.searchParams.get("keyword") || "");
  });
  const search = page.getByPlaceholder("搜索日志...");
  await search.pressSequentially("sample");
  await expect(page.getByText("info-sample")).toBeVisible();
  expect(keywords).toEqual(["sample"]);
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

test("文件管理切到后台后停止轮询，回到前台后立刻显示最新状态", async ({ page }) => {
  await subscriptions(page);
  let requests = 0;
  await page.route("**/apis/v1/bangumis/live/torrents*", route => route.fulfill({
    json: [{
      hash: "first", name: "Sample - 03.mkv", rssGUID: "第 3 集", status: "downloading",
      downloadSpeed: ++requests * 1024, progress: 0.5, createdAt: "2026-12-01T00:00:00Z",
    }],
  }));
  await page.clock.install();
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await page.getByRole("tab", { name: "文件管理" }).click();
  await expect(page.getByText("1.00 KiB/s")).toBeVisible();
  const visibility = (hidden: boolean) => page.evaluate(hidden => {
    Object.defineProperty(document, "hidden", { configurable: true, value: hidden });
    document.dispatchEvent(new Event("visibilitychange"));
  }, hidden);
  await visibility(true);
  await page.clock.runFor(3200);
  expect(requests).toBe(1);
  await visibility(false);
  await expect(page.getByText("2.00 KiB/s")).toBeVisible();
});

test.describe("移动端首页", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("轻触海报只展开当前卡片，再选择字幕组进入详情", async ({ page }) => {
    await subscriptions(page);
    await page.route("**/apis/v1/bangumis/base*", route => route.fulfill({
      json: [show, { ...show, bangumiName: "第二部", releaseGroups: [disabled] }],
    }));
    await page.goto("/");
    const first = page.getByRole("button", { name: "下载测试 第 1 季字幕组" });
    const second = page.getByRole("button", { name: "第二部 第 1 季字幕组" });
    await second.tap();
    await expect(second).toHaveAttribute("aria-expanded", "true");
    await first.tap();
    await expect(second).toHaveAttribute("aria-expanded", "false");
    await expect(first).toHaveAttribute("aria-expanded", "true");
    await expect(page.getByRole("tab", { name: "配置信息" })).toHaveCount(0);
    await page.getByRole("button", { name: "当前组 (3/12)" }).tap();
    await expect(page.getByRole("tab", { name: "配置信息" })).toBeVisible();
    await page.route("**/apis/v1/bangumis/live/torrents*", route => route.fulfill({
      json: [{
        hash: "mobile", name: "移动端示例.mkv", rssGUID: "示例标题", status: "downloadPaused",
        season: 1, episode: 3, createdAt: "2026-12-01T00:00:00Z",
      }],
    }));
    await page.getByRole("tab", { name: "文件管理" }).tap();
    await page.getByRole("button", { name: /移动端示例/ }).tap();
    await expect(page.getByRole("dialog").getByText("RSS订阅项:")).toBeVisible();
  });
});

test("磁力目录折叠、季集编辑与重新展开后仍对应原文件", async ({ page }) => {
  await seedAuthenticatedSession(page);
  const files = ["Pack/Show - 01.mkv", "Pack/Show - 02.mkv", "Pack/Extras/Trailer.mkv"]
    .map((fileName, i) => ({
      fileName, media: true, download: true, episode: i + 1, season: 1, linkFile: "",
    }));
  const task = {
    taskID: "tree", torrent: { name: "剧集包", hash: "abc", size: 65536 },
    status: "init success", downloadStatus: "downloaded", downloadType: "tv",
    downloadSpeed: 0, progress: 1, meta: { chineseName: "示例剧集", year: "2026", tmdbID: 0 },
    createdAt: "2026-12-01T00:00:00Z",
  };
  await page.route("**/apis/v1/magnets?*", route => route.fulfill({ json: { tasks: [task], total: 1 } }));
  const lookups: string[] = [];
  await page.route("**/apis/v1/magnets/tree/files?*", route => {
    lookups.push(new URL(route.request().url()).searchParams.get("similar_file_path") || "");
    return route.fulfill({ json: files.slice(0, 2).map(f => f.fileName) });
  });
  await page.route("**/apis/v1/magnets/tree", route => route.fulfill({
    json: {
      ...task, mediaCandidates: files.map(f => f.fileName),
      completedFiles: files.map(f => f.fileName), torrent: { ...task.torrent, files },
    },
  }));
  await page.goto("/download");
  await page.getByText("剧集包", { exact: true }).click();
  const detail = page.getByRole("dialog", { name: "磁力任务详情" });
  await expect(detail.getByText("Show - 01.mkv", { exact: true })).toBeVisible();
  await expect(detail.getByText("Trailer.mkv", { exact: true })).toHaveCount(0);
  await detail.getByText("Extras", { exact: true }).click();
  await expect(detail.getByText("Trailer.mkv", { exact: true })).toBeVisible();
  const labels = detail.getByTitle("点击修改季集信息");
  await expect(labels).toHaveText(["S01E01", "S01E02", "S01E03"]);
  await labels.nth(1).click();
  const editor = page.getByRole("dialog", { name: "编辑季集信息" });
  await editor.getByRole("spinbutton").nth(1).fill("12");
  await editor.getByRole("button", { name: "保存设置" }).click();
  await expect(labels).toHaveText(["S01E01", "S01E12", "S01E03"]);
  const root = detail.getByText("Pack", { exact: true });
  await root.click();
  await expect(labels).toHaveCount(0);
  await root.click();
  await expect(labels).toHaveText(["S01E01", "S01E12"]);
  await labels.nth(1).click();
  await expect(editor.getByRole("spinbutton").nth(1)).toHaveValue("12");
  await editor.getByRole("button", { name: "取消" }).click();
  await expect(labels).toHaveText(["S01E01", "S01E12"]);
  expect(lookups).toHaveLength(0);
  await detail.getByRole("button", { name: "批量设置相似文件" }).first().click();
  const batch = page.getByRole("dialog", { name: "批量编辑相似文件" });
  await expect(batch.getByText("识别结果预览 (2 个文件)")).toBeVisible();
  expect(lookups).toEqual([files[0].fileName]);
  await batch.getByPlaceholder("+n 或 -n").fill("2");
  await batch.getByRole("button", { name: "确认批量修改" }).click();
  await expect(labels).toHaveText(["S01E03", "S01E14"]);
});

test("保存订阅后刷新字幕组进度，保留表单和当前选中组", async ({ page }) => {
  await subscriptions(page);
  let saved = false;
  await page.route("**/apis/v1/bangumis/live", async route => {
    if (route.request().method() !== "PUT") return route.fallback();
    saved = route.request().postDataJSON().active === false;
    await route.fulfill({ json: {} });
  });
  await page.route("**/apis/v1/bangumis/base*", async route => {
    if (!saved) return route.fallback();
    await route.fulfill({ json: [{ ...show, releaseGroups: [{ ...group, lastAirEpisode: 4, active: false }] }] });
  });
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  const active = page.getByRole("switch", { name: "订阅状态" });
  await active.click();
  await page.getByRole("button", { name: "保存配置" }).click();
  await expect(page.getByRole("button", { name: "当前组 (4/12)" })).toBeVisible();
  await expect(active).not.toBeChecked();
});

test("同季摘要暂时失败时仍能通过剧集接口找到被筛掉的组", async ({ page }) => {
  await subscriptions(page, true);
  await page.addInitScript(() => localStorage.setItem("subscription-show-active-only", "true"));
  await page.route("**/apis/v1/bangumis/base*", route => {
    if (!new URL(route.request().url()).searchParams.has("name")) return route.fallback();
    return route.fulfill({ status: 503, json: { error: "摘要暂不可用" } });
  });
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await expect(page.getByRole("button", { name: "旧组 (3/12)" })).toBeVisible({ timeout: 3000 });
  await expect(page.getByLabel("存在重复单集")).toBeVisible();
});

test("近期更新翻页和切换日期后，延迟的旧请求不能覆盖当前列表", async ({ page }) => {
  await subscriptions(page);
  let release!: () => void;
  const held = new Promise<void>(resolve => { release = resolve; });
  let started!: () => void;
  const pending = new Promise<void>(resolve => { started = resolve; });
  let completed!: () => void;
  const finished = new Promise<void>(resolve => { completed = resolve; });
  let firstRange = "";
  const row = {
    hash: "demo", season: 1, episode: 5, status: "transferred", torrentName: "Show - 05.mkv",
    posterURL: "/placeholder.svg", createdAt: "2026-12-01T00:00:00Z",
  };
  await page.route("**/apis/v1/torrents/recent*", async route => {
    const params = new URL(route.request().url()).searchParams;
    const start = params.get("start_time")!;
    if (!firstRange) firstRange = start;
    if (params.get("page") === "2") {
      started();
      await held;
      try {
        await route.fulfill({ json: { torrents: [{ ...row, bangumiName: "旧页内容" }], total: 6 } });
      } finally {
        completed();
      }
    } else {
      const bangumiName = firstRange === start ? "第一页内容" : "今日内容";
      await route.fulfill({ json: { torrents: [{ ...row, bangumiName }], total: 6 } });
    }
  });
  await page.goto("/");
  await page.getByRole("button", { name: "近期更新" }).click();
  const dialog = page.getByRole("dialog", { name: "近期更新" });
  await expect(dialog.getByText("第一页内容")).toBeVisible();
  await dialog.getByText("2", { exact: true }).click();
  await pending;
  try {
    await dialog.getByRole("tab", { name: "今天" }).click();
    await expect(dialog.getByText("今日内容")).toBeVisible();
  } finally {
    release();
  }
  await finished;
  await page.waitForLoadState("networkidle");
  await expect(dialog.getByText("今日内容")).toBeVisible({ timeout: 1800 });
  await expect(dialog.getByText("旧页内容")).toHaveCount(0);
});

test("近期更新为空时可以关闭并重新打开", async ({ page }) => {
  await subscriptions(page);
  await page.route("**/apis/v1/torrents/recent*", route => route.fulfill({ json: { torrents: [], total: 0 } }));
  await page.goto("/");
  for (let i = 0; i < 2; i++) {
    await page.getByRole("button", { name: "近期更新" }).click();
    await expect(page.getByText("现在还没有更新哦")).toBeVisible();
    await expect(page.getByRole("img", { name: "暂无更新" })).toHaveJSProperty("naturalWidth", 256);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog", { name: "近期更新" })).toHaveCount(0);
  }
});

test("首页用户菜单能打开和取消修改账号，退出后显示登录表单", async ({ page }) => {
  await subscriptions(page);
  await page.goto("/");
  const menu = page.getByRole("button", { name: "User menu" });
  await menu.click();
  await page.getByRole("menuitem", { name: "修改账号" }).click();
  const change = page.getByRole("dialog", { name: "修改账号" });
  await expect(change).toBeVisible();
  await change.getByRole("button", { name: "取消" }).click();
  await expect(change).toHaveCount(0);
  await page.keyboard.press("Escape");
  await menu.click();
  await page.getByRole("menuitem", { name: "注销登录" }).click();
  await expect(page.getByRole("button", { name: "登录" })).toBeVisible();
  await expect(page.getByRole("img", { name: "Logo" })).toHaveJSProperty("naturalWidth", 256);
});

test("磁力下载暂停后降低轮询频率，任务完成后停止刷新", async ({ page }) => {
  await seedAuthenticatedSession(page);
  await page.clock.install();
  let requests = 0;
  let status = "downloadPaused";
  await page.route("**/apis/v1/magnets?*", route => {
    requests++;
    return route.fulfill({ json: {
      total: 1, tasks: [{ ...activeMagnet, downloadStatus: status, progress: 0.5 }],
    } });
  });
  await page.goto("/download");
  await expect(page.getByText("下载暂停", { exact: true })).toBeVisible();
  const initial = requests;
  await page.clock.fastForward(5000);
  expect(requests).toBe(initial);
  status = "downloading";
  await page.clock.fastForward(5000);
  await expect(page.getByText("50%", { exact: true })).toBeVisible();
  expect(requests).toBe(initial + 1);
  status = "transferred";
  await page.clock.fastForward(1100);
  await expect(page.getByText("转移完成", { exact: true })).toBeVisible();
  await page.clock.fastForward(25000);
  expect(requests).toBe(initial + 2);
});

test("磁力翻页优先于未完成的旧轮询，旧页结果不能覆盖新页", async ({ page }) => {
  await seedAuthenticatedSession(page);
  let holdPoll = false;
  let release!: () => void;
  const held = new Promise<void>(resolve => { release = resolve; });
  let completed!: () => void;
  const finished = new Promise<void>(resolve => { completed = resolve; });
  let slowRequests = 0;
  await page.route("**/apis/v1/magnets?*", async route => {
    const first = new URL(route.request().url()).searchParams.get("page") === "1";
    const slow = holdPoll && first;
    if (slow) {
      slowRequests++;
      await held;
    }
    const task = first ? activeMagnet : {
      ...activeMagnet, taskID: "page2", torrent: { ...activeMagnet.torrent, name: "第二页任务" },
      downloadStatus: "transferred",
    };
    try {
      await route.fulfill({ json: { tasks: [task], total: 11 } });
    } finally {
      if (slow) completed();
    }
  });
  await page.goto("/download");
  await expect(page.getByText("Sample Pack", { exact: true })).toBeVisible();
  holdPoll = true;
  await expect.poll(() => slowRequests).toBe(1);
  try {
    await page.getByText("2", { exact: true }).click();
    await expect(page.getByText("第二页任务")).toBeVisible();
  } finally {
    release();
  }
  await finished;
  await page.waitForLoadState("networkidle");
  await expect(page.getByText("第二页任务")).toBeVisible();
  await expect(page.getByText("Sample Pack", { exact: true })).toHaveCount(0);
  expect(slowRequests).toBe(1);
});

test("首页按需创建字幕组菜单，键盘展开后可选择目标组", async ({ page }) => {
  await subscriptions(page, true);
  await page.goto("/");
  const poster = page.getByRole("button", { name: "下载测试 第 1 季字幕组" });
  await expect(poster).toHaveAttribute("aria-expanded", "false");
  await expect(page.getByText("当前组 (3/12)", { exact: true })).toHaveCount(0);
  await poster.focus();
  await page.keyboard.press("Enter");
  await expect(poster).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByRole("button", { name: "旧组 (3/12)" })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "当前组 (3/12)" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("tab", { name: "配置信息" })).toBeVisible();
});

test("长列表滚到末尾后海报、角标和字幕组可用，返回首行时网格高度稳定", async ({ page }) => {
  await subscriptions(page);
  const items = Array.from({ length: 120 }, (_, i) => ({
    ...show, bangumiName: "长列表" + i,
    releaseGroups: [{ ...group, subscriptionID: "sub-" + i }],
  }));
  await page.route("**/apis/v1/bangumis/base*", route => route.fulfill({ json: items }));
  await page.route("**/apis/v1/bangumis/cleanable*", route => route.fulfill({ json: ["sub-119"] }));
  await page.goto("/");
  const first = page.getByRole("button", { name: "长列表0 第 1 季字幕组", exact: true });
  const last = page.getByRole("button", { name: "长列表119 第 1 季字幕组", exact: true });
  await expect(first).toBeInViewport();
  await expect(last).not.toBeInViewport();
  const poster = page.getByRole("img", { name: "长列表119", exact: true });
  await expect(poster).toHaveAttribute("loading", "lazy");
  const scrollArea = page.locator("main .overflow-auto").filter({ has: first }).last();
  const height = await scrollArea.evaluate(el => el.scrollHeight);
  await last.scrollIntoViewIfNeeded();
  await expect(page.getByText("可清理", { exact: true })).toBeInViewport();
  await expect.poll(() => poster.evaluate(el => (el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
  await last.hover();
  await expect(page.getByRole("button", { name: "当前组 (3/12)" })).toBeInViewport();
  await page.mouse.move(0, 0);
  await first.scrollIntoViewIfNeeded();
  await expect(first).toBeInViewport();
  expect(await scrollArea.evaluate(el => el.scrollHeight)).toBe(height);
});

const readyFile = {
  name: "当前组文件.mkv", hash: "live-hash", status: "downloaded", rssGUID: "当前组第三集",
  season: 1, episode: 3, createdAt: "2026-12-01T00:00:00Z",
};
const otherFile = { ...readyFile, name: "旧组文件.mkv", hash: "old-hash", rssGUID: "旧组第三集" };

async function holdResponse(page: Page, pattern: string, json: unknown) {
  let release!: () => void;
  let start!: () => void;
  const started = new Promise<void>(resolve => { start = resolve; });
  const hold = new Promise<void>(resolve => { release = resolve; });
  await page.route(pattern, async route => {
    start();
    await hold;
    await route.fulfill({ json });
  });
  return { started, release };
}

async function openFiles(page: Page) {
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await page.getByRole("tab", { name: "文件管理" }).click();
}

for (const action of ["转移", "删除"]) {
  test(`${action}返回时已经切组，保留新组正在加载的文件`, async ({ page }) => {
    await subscriptions(page, true);
    let calls = 0;
    await page.route("**/apis/v1/bangumis/live/torrents*", route => {
      calls++;
      return route.fulfill({ json: [readyFile] });
    });
    const transfer = action === "转移";
    const write = await holdResponse(page, transfer ? "**/torrents/live-hash/transfer" : "**/torrents/live-hash?*", {});
    const read = await holdResponse(page, "**/bangumis/old/torrents*", [otherFile]);
    await openFiles(page);
    if (transfer) {
      await page.locator("button:has(.lucide-circle-arrow-right)").click();
    } else {
      await page.getByRole("tabpanel").locator('button[aria-haspopup="menu"]').click();
      await page.getByRole("menuitem", { name: "删除媒体库文件" }).click();
    }
    await write.started;
    await page.locator(".subscription-detail-card").getByRole("button", { name: "旧组 (3/12)" }).click();
    await read.started;
    write.release();
    await expect(page.getByText(transfer ? "已重新转移文件" : "文件删除成功", { exact: true }).first()).toBeVisible();
    read.release();
    await expect(page.getByText(otherFile.name, { exact: true })).toBeVisible();
    await expect(page.getByText(readyFile.name, { exact: true })).toHaveCount(0);
    expect(calls).toBe(1);
    await page.route("**/torrents/old-hash/transfer", route => route.fulfill({ json: {} }));
    const next = page.waitForRequest("**/torrents/old-hash/transfer");
    await page.locator("button:has(.lucide-circle-arrow-right)").click();
    await next;
  });
}

test("转移完成时已翻页，磁力列表和后续操作都属于第二页", async ({ page }) => {
  await seedAuthenticatedSession(page);
  const first = { ...activeMagnet, downloadStatus: "downloaded" };
  const second = {
    ...first, taskID: "next", torrent: { ...first.torrent, name: "第二页已下载任务", hash: "next" },
  };
  let reads = 0;
  await page.route("**/magnets?*", route => {
    reads++;
    return route.fulfill({ json: { total: 11, tasks: [first] } });
  });
  const write = await holdResponse(page, "**/torrents/abc/transfer", {});
  const read = await holdResponse(page, "**/magnets?*page=2*", { total: 11, tasks: [second] });
  await page.goto("/download");
  await page.locator("button:has(.lucide-arrow-up-from-line)").click();
  await write.started;
  const initial = reads;
  await page.getByText("2", { exact: true }).click();
  await read.started;
  write.release();
  await expect(page.getByText("文件转移已完成", { exact: true }).first()).toBeVisible();
  read.release();
  await expect(page.getByText(second.torrent.name, { exact: true })).toBeVisible();
  await expect(page.getByText(first.torrent.name, { exact: true })).toHaveCount(0);
  expect(reads).toBe(initial);
  await page.route("**/torrents/next/transfer", route => route.fulfill({ json: {} }));
  const next = page.waitForRequest("**/torrents/next/transfer");
  await page.locator("button:has(.lucide-arrow-up-from-line)").click();
  await next;
});

for (const firstRead of ["已返回", "未打开", "未返回", "失败", "成功但总览更新失败"]) {
  test(`文件首次读取${firstRead}，从剧集管理回到同组能识别自动转移且不重复加载总览`, async ({ page }) => {
    await subscriptions(page, true);
    const fourth = { ...readyFile, name: "第四集.mkv", episode: 4, rssGUID: "新到第四集" };
    let moved = false;
    const retry = firstRead === "成功但总览更新失败";
    let overviews = 0;
    await page.route("**/bangumis/live/episodes*", route => {
      overviews++;
      if (retry && overviews === 2) return route.fulfill({ status: 503, json: { error: "请重试" } });
      return route.fulfill({ json: {
        ...show, releaseGroups: [{ ...group, lastAirEpisode: moved ? 4 : 3 }, disabled],
        duplicateEpisodeCount: 0,
        episodes: [{ episode: 4, season: 1, duplicated: false, files: [{
          ...group, torrentName: fourth.name, torrentHash: fourth.hash, fileName: fourth.name,
          torrentStatus: moved ? "transferred" : "downloaded", effectiveStatus: moved ? "active" : "downloaded",
        }] }],
      } });
    });
    await page.route("**/bangumis/live/torrents*", route => route.fulfill({
      json: [moved ? { ...fourth, status: "transferred", name: "已转移文件.mkv" } : fourth],
    }));
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    const files = page.getByRole("tab", { name: "文件管理" });
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    if (firstRead === "未返回" || firstRead === "失败") {
      await page.route("**/bangumis/live/torrents*", async route => {
        if (firstRead === "未返回") await held;
        await route.fulfill({ status: 503, json: { error: "首次读取未成功" } });
      }, { times: 1 });
    }
    if (firstRead !== "未打开") {
      const request = page.waitForRequest("**/bangumis/live/torrents*");
      await files.click();
      await request;
      if (firstRead === "已返回" || retry) await expect(page.getByText(fourth.name, { exact: true })).toBeVisible();
      if (firstRead === "失败") await expect(page.getByRole("button", { name: "重新获取" })).toBeVisible();
    }
    const overview = page.getByRole("button", { name: /剧集管理/ });
    await overview.click();
    await expect(page.getByLabel("当前组 S01E04 已下载")).toBeVisible();
    release();
    moved = true;
    const failure = retry && page.waitForResponse(res => res.url().includes("/live/episodes") && res.status() === 503);
    await page.locator(".subscription-detail-card").getByRole("button", { name: "当前组 (3/12)" }).click();
    if (firstRead === "未打开") await files.click();
    await expect(page.getByText("已转移文件.mkv", { exact: true })).toBeVisible();
    const current = page.locator(".subscription-detail-card").getByRole("button", { name: "当前组 (4/12)" });
    if (failure) {
      await (await failure).finished();
      await expect(page.locator(".subscription-detail-card").getByRole("button", { name: "当前组 (3/12)" })).toBeVisible();
    } else {
      await expect(current).toBeVisible();
    }
    await overview.click();
    await expect(page.getByLabel("当前组 S01E04 生效")).toBeVisible();
    await current.click();
    await expect(page.getByText("已转移文件.mkv", { exact: true })).toBeVisible();
    expect(overviews).toBe(retry ? 3 : 2);
  });
}

test("详情晚于文件页返回时仍有简介，切组后只展示新组资料", async ({ page }) => {
  await subscriptions(page, true);
  const slow = await holdResponse(page, "**/apis/v1/bangumis/live", {
    ...groupDetail, genres: "科幻", overview: "初始组简介", year: "2025",
  });
  let reads = 0;
  await page.route("**/bangumis/*/torrents*", route => {
    reads++;
    return route.fulfill({ json: [route.request().url().includes("/old/") ? otherFile : readyFile] });
  });
  await openFiles(page);
  await slow.started;
  await expect(page.getByText(readyFile.name, { exact: true })).toBeVisible();
  slow.release();
  await expect(page.getByText("初始组简介")).toBeVisible();
  await expect(page.getByText("科幻", { exact: true })).toBeVisible();
  await page.locator(".subscription-detail-card").getByRole("button", { name: "旧组 (3/12)" }).click();
  await expect(page.getByText(otherFile.name, { exact: true })).toBeVisible();
  await expect(page.getByText("另一组简介")).toBeVisible();
  await expect(page.getByText("冒险", { exact: true })).toBeVisible();
  await expect(page.getByText("(2026)", { exact: true })).toBeVisible();
  await expect(page.getByText("初始组简介")).toHaveCount(0);
  await page.getByRole("tab", { name: "配置信息" }).click();
  await expect(page.getByLabel("集数偏移", { exact: true })).toHaveValue("5");
  expect(reads).toBe(2);
});

test("立即执行返回前切组，旧组的 RSS 结果不会写入新组", async ({ page }) => {
  await subscriptions(page, true);
  const current = { guid: "one", match: true, title: "第一组条目" };
  const other = { guid: "two", match: true, title: "第二组条目" };
  await page.route("**/bangumis/live/rss_match", route => route.fulfill({ json: [current] }));
  await page.route("**/bangumis/old/rss_match", route => route.fulfill({ json: [other] }));
  const run = await holdResponse(page, "**/bangumis/live/download", {});
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await page.getByRole("tab", { name: "订阅预览" }).click();
  await expect(page.getByText(current.title)).toBeVisible();
  await page.getByRole("button", { name: "立即执行" }).click();
  await run.started;
  await page.locator(".subscription-detail-card").getByRole("button", { name: "旧组 (3/12)" }).click();
  await expect(page.getByText(other.title)).toBeVisible();
  run.release();
  await expect(page.getByText("已完成RSS订阅项检测下载", { exact: true }).first()).toBeVisible();
  await expect(page.getByText(other.title)).toBeVisible();
  await expect(page.getByText(current.title)).toHaveCount(0);
});

test("切组后首次读取失败时，不会留下原组文件或操作按钮", async ({ page }) => {
  await subscriptions(page, true);
  await page.route("**/bangumis/live/torrents*", route => route.fulfill({ json: [readyFile] }));
  await page.route("**/bangumis/old/torrents*", route => route.fulfill({
    status: 503, json: { error: "下载器不可用" },
  }));
  await openFiles(page);
  await expect(page.getByText(readyFile.name, { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "旧组 (3/12)" }).click();
  await expect(page.getByRole("button", { name: "重新获取" })).toBeVisible();
  await expect(page.getByText(readyFile.name, { exact: true })).toHaveCount(0);
  await expect(page.locator("button:has(.lucide-circle-arrow-right)")).toHaveCount(0);
});

async function removeFromOverview(page: Page, releaseGroup: string) {
  await page.getByRole("button", { name: `删除 ${releaseGroup} 订阅` }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "确认删除" }).click();
  await expect(page.getByRole("button", { name: /剧集管理/ })).toHaveCount(0);
}

for (const action of ["保存配置", "转移"]) {
  test(`删至单组后${action}只刷新同季摘要，不再读取完整剧集`, async ({ page }) => {
    await subscriptions(page, true);
    const [removed, kept] = action === "保存配置" ? [group, disabled] : [disabled, group];
    let single = false;
    let changed = false;
    const overviews: string[] = [];
    const summaries: string[] = [];
    const remaining = () => ({ ...show, releaseGroups: [{ ...kept, lastAirEpisode: changed ? 4 : 3 }] });
    await page.route("**/bangumis/*/episodes*", route => {
      overviews.push(new URL(route.request().url()).pathname);
      if (!single) return route.fallback();
      return route.fulfill({ json: { ...remaining(), duplicateEpisodeCount: 0, episodes: [] } });
    });
    await page.route(`**/bangumis/${removed.subscriptionID}?*`, route => {
      single = route.request().method() === "DELETE";
      return route.fulfill({ json: {} });
    });
    await page.route("**/bangumis/base*", route => {
      if (!single) return route.fallback();
      const params = new URL(route.request().url()).searchParams;
      if (params.get("summary") === "true" && !params.has("active")) {
        summaries.push(`${params.get("name")}/${params.get("season")}`);
      }
      return route.fulfill({ json: [remaining()] });
    });
    await page.route("**/bangumis/live/torrents*", route => route.fulfill({ json: [readyFile] }));
    const write = action === "保存配置" ? "**/bangumis/old" : "**/torrents/live-hash/transfer";
    await page.route(write, route => {
      if (route.request().method() === "GET") return route.fallback();
      changed = true;
      return route.fulfill({ json: {} });
    });

    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    await page.getByRole("button", { name: /剧集管理/ }).click();
    await removeFromOverview(page, removed.releaseGroup);
    if (action === "保存配置") {
      await page.getByRole("button", { name: "保存配置" }).click();
    } else {
      await page.getByRole("tab", { name: "文件管理" }).click();
      await page.locator("button:has(.lucide-circle-arrow-right)").click();
    }
    await expect(page.getByRole("button", { name: `${kept.releaseGroup} (4/12)` })).toBeVisible();
    expect(overviews).toEqual(["/apis/v1/bangumis/live/episodes"]);
    expect(summaries).toEqual(["下载测试/1", "下载测试/1"]);

    if (action === "保存配置") {
      // 在其他页面重新添加字幕组，下一次保存应恢复完整总览，使用仍选中的订阅。
      single = false;
      await page.getByRole("button", { name: "保存配置" }).click();
      await expect(page.getByLabel("存在重复单集")).toBeVisible();
      expect(overviews.at(-1)).toBe("/apis/v1/bangumis/old/episodes");
    }
  });
}

for (const source of ["总览已记录", "修改定位后才识别"]) {
  test(`删至单组后首次读到后台转移的文件（${source}），只补读一次摘要`, async ({ page }) => {
    await subscriptions(page, true);
    const correctLocation = source === "修改定位后才识别";
    const fourth = { ...readyFile, name: "Sample - 04.mkv", episode: 4 };
    let deleted = false;
    let transferred = false;
    let overviews = 0;
    const summaries: URLSearchParams[] = [];
    await page.route("**/bangumis/*/episodes*", route => {
      overviews++;
      if (correctLocation) return route.fallback(); // 旧定位下没有第四集的哈希。
      return route.fulfill({ json: {
        ...show, releaseGroups: [group, disabled], duplicateEpisodeCount: 0,
        episodes: [{ episode: 4, season: 1, duplicated: false, files: [{
          ...group, torrentName: fourth.name, torrentHash: fourth.hash, fileName: fourth.name,
          torrentStatus: "downloaded", effectiveStatus: "downloaded",
        }] }],
      } });
    });
    await page.route("**/bangumis/old?*", route => {
      deleted = true;
      return route.fulfill({ json: {} });
    });
    await page.route("**/bangumis/base*", route => {
      if (!deleted) return route.fallback();
      if (transferred) summaries.push(new URL(route.request().url()).searchParams);
      const kept = { ...group, lastAirEpisode: transferred ? 4 : 3 };
      return route.fulfill({ json: [{ ...show, releaseGroups: [kept] }] });
    });
    await page.route("**/bangumis/live/torrents*", route => route.fulfill({
      json: [{ ...fourth, status: "transferred" }],
    }));
    if (correctLocation) {
      await page.route("**/bangumis/live", route => route.fulfill({
        json: { ...groupDetail, episodeLocation: "第{ep}话" },
      }));
    }
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    await page.getByRole("button", { name: /剧集管理/ }).click();
    if (!correctLocation) await expect(page.getByLabel("当前组 S01E04 已下载")).toBeVisible();
    await removeFromOverview(page, "旧组");
    if (correctLocation) {
      const location = page.getByLabel("集数定位", { exact: true });
      await expect(location).toHaveValue("第{ep}话");
      await location.fill("- {ep}");
      const update = page.waitForRequest(req => req.method() === "PUT" && req.url().endsWith("/bangumis/live"));
      const saved = page.waitForResponse("**/bangumis/base*");
      await page.getByRole("button", { name: "保存配置" }).click();
      expect((await update).postDataJSON().episodeLocation).toBe("- {ep}");
      await saved;
      await page.route("**/bangumis/live/torrents*", route =>
        route.fulfill({ status: 503, json: { error: "首次读取失败" } }), { times: 1 });
    }
    await expect(page.getByRole("button", { name: "当前组 (3/12)" })).toBeVisible();
    transferred = true;
    const files = page.getByRole("tab", { name: "文件管理" });
    await files.click();
    if (correctLocation) await page.getByRole("button", { name: "重新获取" }).click();
    await expect(page.getByRole("button", { name: "当前组 (4/12)" })).toBeVisible();
    await page.getByRole("tab", { name: "配置信息" }).click();
    await files.click();
    await expect(page.getByText(fourth.name, { exact: true })).toBeVisible();
    expect(overviews).toBe(1);
    expect(summaries.map(params => Object.fromEntries(params))).toEqual([
      { name: show.bangumiName, season: "1", summary: "true" },
    ]);
  });
}

for (const [tab, endpoint] of [["文件管理", "torrents"], ["订阅预览", "rss_match"]]) {
  test(`${tab}未返回就进入剧集管理，删除确认框能退出且只提交一次`, async ({ page }) => {
    await subscriptions(page, true);
    const read = await holdResponse(page, `**/bangumis/live/${endpoint}*`, []);
    const deletes: string[] = [];
    await page.route("**/bangumis/old?*", route => {
      deletes.push(route.request().method() + new URL(route.request().url()).pathname);
      return route.fulfill({ json: {} });
    });
    await page.route("**/bangumis/base*", route => {
      if (!deletes.length) return route.fallback();
      return route.fulfill({ json: [show] });
    });
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    await page.getByRole("tab", { name: tab }).click();
    await read.started;
    await page.getByRole("button", { name: /剧集管理/ }).click();
    const remove = page.getByRole("button", { name: "删除 旧组 订阅" });
    const dialog = page.getByRole("alertdialog", { name: "确认删除订阅" });
    try {
      await remove.click();
      const cancel = dialog.getByRole("button", { name: "取消" });
      await expect(cancel).toBeEnabled();
      await cancel.click();
      await expect(dialog).toHaveCount(0);
      await remove.click();
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      expect(deletes).toHaveLength(0);
      await remove.click();
      await dialog.getByRole("button", { name: "确认删除" }).click();
      await expect(page.getByRole("tab", { name: tab })).toBeVisible();
      expect(deletes).toEqual(["DELETE/apis/v1/bangumis/old"]);
    } finally {
      read.release();
    }
  });
}

for (const inflight of [false, true]) {
  test(`RSS 切组后选择项独立，${inflight ? "旧标记晚到" : "旧选择"}不会影响新组`, async ({ page }) => {
    await subscriptions(page, true);
    const sent: { id: string; guids: string[] }[] = [];
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    await page.route("**/bangumis/*/rss_match", async route => {
      const req = route.request();
      const id = new URL(req.url()).pathname.split("/").at(-2)!;
      if (req.method() === "GET") return route.fulfill({ json: [{
        title: id + " 条目", guid: inflight ? "both" : id + "-guid", processed: false,
      }] });
      sent.push({ id, guids: req.postDataJSON().guids });
      if (id === "live") await held;
      await route.fulfill({ json: {} });
    });
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    await page.getByRole("tab", { name: "订阅预览" }).click();
    const selectAll = page.getByRole("button", { name: "全选", exact: true });
    const mark = page.getByRole("button", { name: /标记已处理/ });
    await selectAll.click();
    if (inflight) {
      await mark.click();
      await expect.poll(() => sent.length).toBe(1);
    }
    await page.getByRole("button", { name: "旧组 (3/12)" }).click();
    await expect(page.getByText("old 条目")).toBeVisible();
    await expect(mark).toHaveCount(0);
    await selectAll.click();
    release();
    if (inflight) await expect(page.getByText("批量标记已更新", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("tabpanel").getByText("未处理", { exact: true })).toBeVisible();
    await mark.click();
    await expect.poll(() => sent.at(-1)).toEqual({ id: "old", guids: [inflight ? "both" : "old-guid"] });
  });
}

test("初次详情加载失败时，返回配置页可重试并保留已加载的草稿", async ({ page }) => {
  await subscriptions(page);
  let reads = 0;
  await page.route("**/bangumis/live", route => ++reads === 1
    ? route.fulfill({ status: 503, json: { error: "详情暂不可用" } })
    : route.fulfill({ json: groupDetail }));
  await page.route("**/bangumis/live/torrents*", route => route.fulfill({ json: [readyFile] }));
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  await expect(page.getByText("获取番剧详情失败", { exact: true }).first()).toBeVisible();
  const files = page.getByRole("tab", { name: "文件管理" });
  const config = page.getByRole("tab", { name: "配置信息" });
  await files.click();
  await expect(page.getByText(readyFile.name, { exact: true })).toBeVisible();
  await config.click();
  const offset = page.getByLabel("集数偏移", { exact: true });
  await expect(offset).toHaveValue("0");
  await offset.fill("7");
  await files.click();
  await config.click();
  await expect(offset).toHaveValue("7");
  expect(reads).toBe(2);
});

test("磁力翻页时不显示旧页的操作，也能在等待期间切回原页", async ({ page }) => {
  await seedAuthenticatedSession(page);
  const first = { ...activeMagnet, downloadStatus: "downloaded" };
  await page.route("**/magnets?*", route => route.fulfill({ json: { total: 11, tasks: [first] } }));
  const pending = await holdResponse(page, "**/magnets?*page=2*", { total: 11, tasks: [] });
  await page.goto("/download");
  await page.getByText("2", { exact: true }).click();
  await pending.started;
  try {
    await expect(page.locator("button:has(.lucide-arrow-up-from-line)")).toHaveCount(0);
    const back = page.getByText("1", { exact: true });
    await expect(back).toBeVisible();
    await back.click();
    await expect(page.getByText(first.torrent.name, { exact: true })).toBeVisible();
  } finally {
    pending.release();
  }
});

for (const action of ["更改每页条数", "返回原页", "返回原页但旧快照迟到"]) {
  test(`转移等待期间${action}，完成时刷新当前磁力任务`, async ({ page }) => {
    const resize = action === "更改每页条数";
    const late = action === "返回原页但旧快照迟到";
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    await seedAuthenticatedSession(page);
    let moved = false;
    const first = { ...activeMagnet, downloadStatus: "downloaded" };
    const second = { ...first, taskID: "other", torrent: { ...first.torrent, hash: "other", name: "另一页任务" } };
    const requests: string[] = [];
    await page.route("**/magnets?*", async route => {
      const params = new URL(route.request().url()).searchParams;
      requests.push(params.get("page") + "/" + params.get("page_size"));
      const current = moved ? { ...first, downloadStatus: "transferred" } : first;
      const tasks = params.get("page") === "2" ? [second] : [current];
      if (late && !moved && requests.includes("2/10") && params.get("page") === "1") await held;
      return route.fulfill({ json: { total: 11, tasks } });
    });
    const write = await holdResponse(page, "**/torrents/abc/transfer", {});
    await page.goto("/download");
    await page.locator("button:has(.lucide-arrow-up-from-line)").click();
    await write.started;
    if (resize) {
      await page.getByRole("combobox").click();
      await page.getByRole("option", { name: /20/ }).click();
    } else {
      await page.getByText("2", { exact: true }).click();
      await expect(page.getByText(second.torrent.name, { exact: true })).toBeVisible();
      await page.getByText("1", { exact: true }).click();
    }
    const expected = resize ? "1/20" : "1/10";
    await expect.poll(() => requests.at(-1)).toBe(expected);
    if (!late) {
      await expect(page.getByText(first.torrent.name, { exact: true })).toBeVisible();
      await expect(page.getByText("已下载", { exact: true })).toBeVisible();
    }
    const previous = requests.length;
    moved = true;
    write.release();
    await expect(page.getByText("文件转移已完成", { exact: true }).first()).toBeVisible();
    release();
    await expect(page.getByText("转移完成", { exact: true })).toBeVisible();
    expect(requests.slice(previous)).toEqual([expected]);
  });
}

for (const mark of [false, true]) {
  test(`RSS ${mark ? "标记" : "执行"}期间重新进入相同订阅，完成时更新预览`, async ({ page }) => {
    await subscriptions(page);
    let processed = false;
    let start!: () => void;
    let release!: () => void;
    const started = new Promise<void>(resolve => { start = resolve; });
    const held = new Promise<void>(resolve => { release = resolve; });
    await page.route("**/bangumis/live/{rss_match,download}", async route => {
      const req = route.request();
      if (req.method() === "GET") return route.fulfill({ json: [{
        match: true, guid: "same", title: "本组待处理项", processed,
      }] });
      expect(req.url()).toContain(mark ? "/rss_match" : "/download");
      start();
      await held;
      processed = true;
      await route.fulfill({ json: {} });
    });
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    const preview = page.getByRole("tab", { name: "订阅预览" });
    await preview.click();
    const panel = page.getByRole("tabpanel");
    await expect(panel.getByText("未处理", { exact: true })).toBeVisible();
    if (mark) await page.getByRole("button", { name: "全选", exact: true }).click();
    await page.getByRole("button", { name: mark ? /标记已处理/ : "立即执行" }).click();
    await started;
    await page.getByRole("tab", { name: "配置信息" }).click();
    await preview.click();
    await expect(panel.getByText("未处理", { exact: true })).toBeVisible();
    release();
    await expect(page.getByText(mark ? "批量标记已更新" : "已完成RSS订阅项检测下载", { exact: true }).first()).toBeVisible();
    await expect(panel.getByText("已处理", { exact: true })).toBeVisible();
    await expect(panel.getByText("未处理", { exact: true })).toHaveCount(0);
  });
}

test("文件转移等待期间切回同一订阅，成功后无需等待下一次轮询", async ({ page }) => {
  await subscriptions(page, true);
  let moved = false;
  await page.route("**/bangumis/live/torrents*", route => route.fulfill({
    json: [moved ? { ...readyFile, name: "新生效文件.mkv", status: "transferred" } : readyFile],
  }));
  const write = await holdResponse(page, "**/torrents/live-hash/transfer", {});
  await openFiles(page);
  await page.locator("button:has(.lucide-circle-arrow-right)").click();
  await write.started;
  await page.getByRole("tab", { name: "配置信息" }).click();
  await page.getByRole("tab", { name: "文件管理" }).click();
  await expect(page.getByText(readyFile.name, { exact: true })).toBeVisible();
  moved = true;
  write.release();
  await expect(page.getByText("已重新转移文件", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("新生效文件.mkv", { exact: true })).toBeVisible({ timeout: 3000 });
});

test("RSS 同组重入后若早先的预览仍在等待，执行完成后的结果优先", async ({ page }) => {
  await subscriptions(page);
  const waiting = { guid: "one", title: "正在处理的条目", processed: false, match: true };
  let done = false;
  await page.route("**/bangumis/live/rss_match", route =>
    route.fulfill({ json: [{ ...waiting, processed: done }] }));
  const write = await holdResponse(page, "**/bangumis/live/download", {});
  await page.goto("/");
  await page.getByRole("heading", { name: show.bangumiName }).click();
  const preview = page.getByRole("tab", { name: "订阅预览" });
  await preview.click();
  await expect(page.getByText(waiting.title)).toBeVisible();
  await page.getByRole("button", { name: "立即执行" }).click();
  await write.started;
  await page.getByRole("tab", { name: "配置信息" }).click();
  let start!: () => void;
  let release!: () => void;
  const started = new Promise<void>(resolve => { start = resolve; });
  const hold = new Promise<void>(resolve => { release = resolve; });
  await page.route("**/bangumis/live/rss_match", async route => {
    start();
    await hold;
    await route.fulfill({ json: [waiting] });
  }, { times: 1 });
  await preview.click();
  await started;
  done = true;
  write.release();
  const panel = page.getByRole("tabpanel");
  try {
    await expect(panel.getByText("已处理", { exact: true })).toBeVisible();
  } finally {
    release();
  }
  await page.waitForLoadState("networkidle");
  await expect(panel.getByText("未处理", { exact: true })).toHaveCount(0);
  await expect(panel.getByText("已处理", { exact: true })).toBeVisible();
});

for (const action of ["保存配置", "立即执行", "标记已处理"]) {
  test(`${action}尚未结束，不能确认删除本订阅，可以取消和删除其他组`, async ({ page }) => {
    await subscriptions(page, true);
    let start!: () => void;
    let release!: () => void;
    const started = new Promise<void>(resolve => { start = resolve; });
    const held = new Promise<void>(resolve => { release = resolve; });
    const deletes: string[] = [];
    await page.route("**/bangumis/live**", async route => {
      const req = route.request();
      if (req.method() === "DELETE") {
        deletes.push(new URL(req.url()).pathname);
        return route.fulfill({ json: {} });
      }
      if (req.method() === "GET") {
        if (!req.url().endsWith("rss_match")) return route.fallback();
        return route.fulfill({ json: [{ title: "本组新番", guid: "current", match: true }] });
      }
      start();
      await held;
      await route.fulfill(action === "标记已处理"
        ? { status: 503, json: { error: "标记失败" } } : { json: {} });
    });
    await page.route("**/bangumis/base*", route => deletes.length
      ? route.fulfill({ json: [{ ...show, releaseGroups: [disabled] }] }) : route.fallback());
    await page.goto("/");
    await page.getByRole("heading", { name: show.bangumiName }).click();
    if (action !== "保存配置") {
      await page.getByRole("tab", { name: "订阅预览" }).click();
      await expect(page.getByText("本组新番")).toBeVisible();
      if (action === "标记已处理") await page.getByRole("button", { name: "全选", exact: true }).click();
    }
    await page.getByRole("button", { name: new RegExp(action) }).click();
    await started;
    await page.getByRole("button", { name: /剧集管理/ }).click();
    const remove = page.getByRole("button", { name: "删除 当前组 订阅" });
    const dialog = page.getByRole("alertdialog", { name: "确认删除订阅" });
    const confirm = dialog.getByRole("button", { name: "确认删除", exact: true });
    try {
      await remove.click();
      await expect(confirm).toBeDisabled();
      await expect(dialog.getByRole("status")).toContainText("操作完成后");
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      await page.getByRole("button", { name: "删除 旧组 订阅" }).click();
      await expect(confirm).toBeEnabled();
      await dialog.getByRole("button", { name: "取消" }).click();
      await remove.click();
      await expect(confirm).toBeDisabled();
      expect(deletes).toHaveLength(0);
    } finally {
      release();
    }
    await expect(confirm).toBeEnabled();
    await confirm.click();
    await expect(dialog).toHaveCount(0);
    expect(deletes).toEqual(["/apis/v1/bangumis/live"]);
  });
}

for (const lastPage of [false, true]) {
  test(`磁力删除提交后${lastPage ? "退回存在的末页" : "刷新受位移影响的新页"}`, async ({ page }) => {
    await seedAuthenticatedSession(page);
    const rows = Array.from({ length: 21 }, (_, index) => ({
      ...activeMagnet, taskID: String(index + 1), downloadStatus: "downloaded",
      torrent: { ...activeMagnet.torrent, name: `样本任务 ${index + 1}`, hash: `hash-${index + 1}` },
    }));
    const reads: number[] = [];
    await page.route("**/magnets?*", route => {
      const n = Number(new URL(route.request().url()).searchParams.get("page"));
      reads.push(n);
      return route.fulfill({ json: { total: rows.length, tasks: rows.slice(10 * (n - 1), 10 * n) } });
    });
    const write = await holdResponse(page, `**/magnets/${lastPage ? 21 : 1}?*`, {});
    await page.goto("/download");
    if (lastPage) await page.getByText("3", { exact: true }).click();
    await expect(page.getByText(lastPage ? "样本任务 21" : "样本任务 1", { exact: true })).toBeVisible();
    await page.locator("button:has(.lucide-trash2)").first().click();
    await page.getByRole("button", { name: "确认删除", exact: true }).click();
    await write.started;
    if (!lastPage) {
      await page.getByText("2", { exact: true }).click();
      await expect(page.getByText("样本任务 11", { exact: true })).toBeVisible();
      await page.locator("button:has(.lucide-trash2)").last().click();
      await page.getByRole("alertdialog").getByRole("checkbox").check();
      await expect(page.getByRole("alertdialog")).toContainText("样本任务 20");
    }
    rows.splice(lastPage ? 20 : 0, 1);
    write.release();
    await expect(page.getByText("删除成功", { exact: true }).first()).toBeVisible();
    if (!lastPage) {
      const other = page.getByRole("alertdialog");
      await expect(other.getByRole("button", { name: "取消" })).toBeEnabled();
      await expect(other).toContainText("样本任务 20");
      await expect(other.getByRole("checkbox")).toBeChecked();
      await other.getByRole("button", { name: "取消" }).click();
    }
    await expect(page.getByText(lastPage ? "样本任务 11" : "样本任务 21", { exact: true })).toBeVisible();
    await expect(page.getByText("3", { exact: true })).toHaveCount(0);
    expect(reads.at(-1)).toBe(2);
    const hash = lastPage ? "hash-11" : "hash-12";
    await page.route(`**/torrents/${hash}/transfer`, route => route.fulfill({ json: {} }));
    const transfer = page.waitForRequest(`**/torrents/${hash}/transfer`);
    await page.locator("button:has(.lucide-arrow-up-from-line)").first().click();
    await transfer;
  });
}
