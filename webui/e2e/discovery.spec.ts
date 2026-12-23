import { expect, test, type Page, type Route } from "@playwright/test";
import { seedAuthenticatedSession } from "./helpers/auth";

const schedule = [
  {
    mikanBangumiID: "35",
    name: "星空日记",
    weekday: 1,
    subscribedGroupCount: 1,
  },
  {
    mikanBangumiID: "36",
    name: "未开播",
    weekday: 1,
    releaseGroupsKnownEmpty: true,
  },
  { mikanBangumiID: "37", name: "放映厅", weekday: 7 },
  { mikanBangumiID: "38", name: "特别篇", weekday: 8 },
];
const group = { mikanSubgroupID: "7", name: "夜空组", subscribed: false };
const preview = {
  name: "星空日记",
  releaseGroups: [
    group,
    {
      mikanSubgroupID: "8",
      name: "月亮组",
      subscribed: true,
      subscriptionID: "sub",
    },
  ],
};
const release = (n: number) => ({
  title: `星空日记 第 ${n} 话`,
  magnetLink: `magnet:?xt=urn:btih:${n}`,
  suggestedDownloadType: "tv",
});

const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });

async function openSchedule(
  page: Page,
  handle: (route: Route, url: URL) => Promise<void>
) {
  await seedAuthenticatedSession(page);
  await page.route("**/apis/v1/discovery/**", async (route) => {
    const url = new URL(route.request().url());
    if (
      url.pathname.endsWith("/mikan/bangumis") &&
      !url.searchParams.has("refresh")
    ) {
      return route.fulfill({ json: schedule });
    }
    return handle(route, url);
  });
  await page.goto("/discover");
  await button(page, "星期一，2 部").click();
}

test("切换放送日和筛选只使用季度数据，按需加载单个字幕组并复用详情", async ({
  page,
}) => {
  const calls: string[] = [];
  await openSchedule(page, async (route, url) => {
    calls.push(url.pathname);
    if (url.pathname.endsWith("/35/preview"))
      return route.fulfill({ json: preview });
    if (url.pathname.endsWith("/35/groups/7/resources")) {
      return route.fulfill({ json: { resources: [release(1)] } });
    }
    return route.fulfill({ status: 500 });
  });
  const action = button(page, "为 星空日记 选择字幕组");
  await button(page, "其他，1 部").click();
  await expect(button(page, "查看 特别篇 详情")).toBeVisible();
  await button(page, "星期一，2 部").click();
  await expect(button(page, "未开播 暂无资源")).toBeDisabled();
  await button(page, "已订阅").click();
  await expect(button(page, "查看 未开播 详情")).toHaveCount(0);
  await expect(action).toHaveText("已订阅 1 组");
  expect(calls).toEqual([]);
  await action.click();
  await expect(button(page, "查看 月亮组 的订阅")).toBeVisible();
  expect(calls).toEqual(["/apis/v1/discovery/mikan/bangumis/35/preview"]);
  const expand = button(page, "查看 夜空组 的资源");
  await expand.click();
  await expect(button(page, "下载资源 星空日记 第 1 话")).toBeVisible();
  await page.keyboard.press("Escape");
  await button(page, "查看 星空日记 详情").click();
  await expand.click();
  await expect(button(page, "下载资源 星空日记 第 1 话")).toBeVisible();
  expect(calls).toEqual([
    "/apis/v1/discovery/mikan/bangumis/35/preview",
    "/apis/v1/discovery/mikan/bangumis/35/groups/7/resources",
  ]);
});

test("AniBT 在窄屏按周一至周日排列，放送日独立于首播日期", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const anime = {
    bgmID: "555",
    name: "周二新番",
    weekday: 2,
    airStartDate: "2026-10-03",
  };
  const requests: string[] = [];
  await openSchedule(page, async (route, url) => {
    requests.push(url.pathname);
    if (url.pathname.endsWith("/anibt/bangumis")) {
      return route.fulfill({
        json: [
          anime,
          { bgmID: "556", name: "周日番", weekday: 0 },
          { bgmID: "557", name: "开播时间待定", weekday: 8 },
          { bgmID: "558", name: "剧场版", weekday: 7 },
        ],
      });
    }
    if (url.pathname.endsWith("/555/preview")) {
      return route.fulfill({
        json: {
          ...anime,
          releaseGroups: [
            {
              groupSlug: "a",
              name: "晨光组",
              latestEpisode: 9,
              resourceCount: 27,
              updatedAt: "2026-12-21",
            },
          ],
        },
      });
    }
    return route.fulfill({ status: 500 });
  });

  await button(page, "AniBT").click();
  const days = page
    .getByRole("group", { name: "按放送日筛选" })
    .getByRole("button");
  await expect(days).toHaveCount(7);
  await expect(button(page, "星期二，1 部")).toBeVisible();
  await expect(days).toHaveText([
    "周一0",
    "周二1",
    "周三0",
    "周四0",
    "周五0",
    "周六0",
    "周日1",
  ]);
  // At 768px the persistent sidebar reduces the available width again.
  for (const width of [768, 320]) {
    await page.setViewportSize({ width, height: 640 });
    const fit = await days.evaluateAll((buttons) => {
      const top = buttons[0].getBoundingClientRect().top;
      return buttons.every((day) => {
        const box = day.getBoundingClientRect();
        return (
          box.top === top &&
          box.left >= 0 &&
          box.right <= window.innerWidth &&
          day.scrollWidth <= day.clientWidth + 1
        );
      });
    });
    expect(fit, `星期和数量应在 ${width}px 宽的屏幕上完整显示`).toBe(true);
  }
  await button(page, "星期日，1 部").click();
  await expect(button(page, "查看 周日番 详情")).toBeVisible();
  await button(page, "其他，1 部").click();
  await expect(button(page, "查看 开播时间待定 详情")).toBeVisible();
  await button(page, "星期六，0 部").click();
  await expect(button(page, "查看 周二新番 详情")).toHaveCount(0);
  await button(page, "星期二，1 部").click();
  expect(requests).toEqual(["/apis/v1/discovery/anibt/bangumis"]);
  await button(page, "查看 周二新番 详情").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("周二放送")).toBeVisible();
  await expect(dialog.getByText("2026/10/03 开播")).toBeVisible();
  await expect(dialog.getByText("第 9 集", { exact: true })).toBeVisible();
  await expect(dialog.getByText("第 27 集")).toHaveCount(0);
  await expect(button(page, "订阅字幕组 晨光组")).toBeInViewport();
  expect(requests).toHaveLength(2);
});

test("按组名筛选后可返回原位置，直接订阅不会请求其他组的资源", async ({
  page,
}) => {
  const rows = Array.from({ length: 16 }, (_, i) => ({
    name: `Studio ${i + 1}`,
    mikanSubgroupID: String(i + 1),
  }));
  const requests: string[] = [];
  await openSchedule(page, async (route, url) => {
    if (url.pathname.endsWith("/35/preview"))
      return route.fulfill({
        json: {
          ...preview,
          releaseGroups: [...rows, { ...group, mikanSubgroupID: "77" }],
        },
      });
    requests.push(url.pathname);
    if (url.pathname.endsWith("/35/groups/16/resources"))
      return route.fulfill({ json: { resources: [release(12)] } });
    if (url.pathname.endsWith("/mikan/rss/parse"))
      return route.fulfill({ status: 400, json: { error: "未搜索到番剧" } });
    return route.fulfill({ status: 500 });
  });
  const opener = button(page, "为 星空日记 选择字幕组");
  await opener.click();
  const filter = page.getByRole("searchbox", { name: "筛选字幕组" });
  await filter.fill("无匹配");
  await button(page, "清除筛选").click();
  await expect(filter).toHaveValue("");
  await filter.fill("studio");
  const item = button(page, "查看 Studio 16 的资源");
  await expect(button(page, "查看 夜空组 的资源")).toHaveCount(0);
  await item.scrollIntoViewIfNeeded();
  const before = await item.boundingBox();
  expect(requests).toEqual([]);
  await item.click();
  const back = button(page, "返回字幕组列表");
  await expect(back).toBeFocused();
  await expect(button(page, "下载资源 星空日记 第 12 话")).toBeVisible();
  await back.click();
  await expect(filter).toHaveValue("studio");
  await expect(item).toBeFocused();
  await expect(item).toBeInViewport();
  await expect.poll(async () => (await item.boundingBox())?.y).toBe(before?.y);
  await button(page, "订阅字幕组 Studio 15").click();
  await expect(page.getByText("字幕组解析失败", { exact: true })).toBeVisible();
  expect(requests).toEqual([
    "/apis/v1/discovery/mikan/bangumis/35/groups/16/resources",
    "/apis/v1/discovery/mikan/rss/parse",
  ]);
  // Close the manual TMDB match first, then the directory.
  await page.keyboard.press("Escape");
  await expect(filter).toHaveValue("studio");
  await expect(page.getByRole("dialog", { name: "星空日记" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
});

test("在长列表底部订阅后，置顶的新订阅立即可见", async ({ page }) => {
  let saved = false;
  const rows = Array.from({ length: 18 }, (_, i) => ({
    mikanSubgroupID: String(i + 1),
    name: `字幕组 ${i + 1}`,
  }));
  await openSchedule(page, async (route, url) => {
    if (url.pathname.endsWith("/35/preview")) {
      const releaseGroups = rows.map((row, i) =>
        saved && i === 17
          ? { ...row, subscribed: true, subscriptionID: "new" }
          : row
      );
      return route.fulfill({ json: { name: "星空日记", releaseGroups } });
    }
    if (url.pathname.endsWith("/mikan/rss/parse"))
      return route.fulfill({
        json: {
          name: "星空日记",
          year: "2026",
          tmdbID: 100,
          rssLink: "https://example.test/feed",
          releaseGroup: "字幕组 18",
          season: 1,
          episodeTotalNum: 12,
          airWeekday: 1,
          seasons: [
            {
              number: 1,
              airDate: "2026-10-05",
              airWeekday: 1,
              episodeTotalNum: 12,
            },
          ],
        },
      });
    return route.fulfill({ status: 500 });
  });
  await page.route("**/apis/v1/bangumis", async (route) => {
    saved = route.request().postDataJSON().releaseGroup === "字幕组 18";
    await route.fulfill({ status: 201, json: {} });
  });
  await button(page, "为 星空日记 选择字幕组").click();
  const bottom = button(page, "订阅字幕组 字幕组 18");
  await bottom.scrollIntoViewIfNeeded();
  await expect(button(page, "订阅字幕组 字幕组 1")).not.toBeInViewport();
  await bottom.click();
  await button(page, "确认订阅").click();
  const pinned = button(page, "查看 字幕组 18 的订阅");
  await expect(pinned).toBeInViewport({ ratio: 1 });
  await expect(page.getByRole("listitem").first()).toContainText("字幕组 18");
});

test("切换来源隔离同号番剧，加载更多失败时保留已有资源并可重试", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const takes: string[] = [];
  let parseBody: unknown;
  const anime = { bgmID: "35", name: "星空日记 新版", weekday: 1 };
  await openSchedule(page, async (route, url) => {
    if (url.pathname.endsWith("/mikan/bangumis/35/preview"))
      return route.fulfill({ json: preview });
    if (url.pathname.endsWith("/anibt/bangumis"))
      return route.fulfill({ json: [anime] });
    if (url.pathname.endsWith("/anibt/bangumis/35/preview")) {
      return route.fulfill({
        json: {
          ...anime,
          releaseGroups: [
            { groupSlug: "stars", name: "星光组", resourceCount: 2 },
          ],
        },
      });
    }
    if (url.pathname.endsWith("/35/groups/stars/resources")) {
      takes.push(url.searchParams.get("take") ?? "first");
      if (takes.length === 1)
        return route.fulfill({
          json: {
            resources: [{ ...release(2), releaseGroup: "星光组" }],
            nextTake: 100,
          },
        });
      if (takes.length === 2)
        return route.fulfill({
          status: 502,
          json: { error: "单组资源暂不可用" },
        });
      return route.fulfill({ json: { resources: [release(2), release(1)] } });
    }
    if (url.pathname.endsWith("/anibt/rss/parse")) {
      parseBody = route.request().postDataJSON();
      return route.fulfill({ status: 400, json: { error: "未搜索到番剧" } });
    }
    return route.fulfill({ status: 500 });
  });
  await button(page, "查看 星空日记 详情").click();
  await expect(button(page, "订阅字幕组 夜空组")).toBeVisible();
  await page.keyboard.press("Escape");
  await button(page, "AniBT").click();
  await button(page, "查看 星空日记 新版 详情").click();
  await button(page, "查看 星光组 的资源").click();
  await expect(button(page, "下载资源 星空日记 第 2 话")).toBeVisible();
  await expect(
    page
      .getByRole("dialog")
      .locator("section:visible")
      .getByText("星光组", { exact: true })
  ).toHaveCount(1);
  await button(page, "加载更多资源").click();
  await expect(page.getByText("单组资源暂不可用")).toBeVisible();
  await expect(button(page, "下载资源 星空日记 第 2 话")).toBeVisible();
  await button(page, "重试").click();
  await expect(button(page, "下载资源 星空日记 第 1 话")).toBeVisible();
  await expect(button(page, "下载资源 星空日记 第 2 话")).toHaveCount(1);
  expect(takes).toEqual(["first", "100", "100"]);
  await button(page, "订阅字幕组 星光组").click();
  await expect(page.getByText("字幕组解析失败", { exact: true })).toBeVisible();
  expect(parseBody).toEqual({ bgmID: "35", groupSlug: "stars" });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390
  );
});

test("全站搜索未返回时可以打开本季匹配，切源保留关键词且旧结果不会覆盖", async ({
  page,
}) => {
  let finish!: () => void;
  const pending = new Promise<void>((resolve) => {
    finish = resolve;
  });
  const searches: string[] = [];
  await openSchedule(page, async (route, url) => {
    if (url.pathname.endsWith("/35/preview"))
      return route.fulfill({ json: preview });
    if (url.pathname.endsWith("/search")) {
      searches.push(url.searchParams.get("q") ?? "");
      const old = url.pathname.includes("mikan");
      if (old) await pending;
      return route.fulfill({
        json: {
          bangumis: [],
          bangumiTotal: 0,
          resources: [release(old ? 3 : 4)],
          resourceTotal: 1,
          resourcePage: 1,
          resourcePageSize: 20,
        },
      });
    }
    return route.fulfill({ status: 500 });
  });
  const field = page.getByLabel("搜索番剧和资源");
  await field.fill("星空");
  await field.press("Enter");
  await expect(page.getByText(/先显示本季匹配/)).toBeVisible();
  await button(page, "查看 星空日记 详情").click();
  await expect(button(page, "订阅字幕组 夜空组")).toBeVisible();
  await page.keyboard.press("Escape");
  await button(page, "AniBT").click();
  await expect(button(page, "下载资源 星空日记 第 4 话")).toBeVisible();
  finish();
  await expect(field).toHaveValue("星空");
  await expect(button(page, "下载资源 星空日记 第 3 话")).toHaveCount(0);
  expect(searches).toEqual(["星空", "星空"]);
});

test("刷新失败保留季度结果，剧场版按电影类型打开下载确认", async ({ page }) => {
  await openSchedule(page, async (route, url) => {
    if (url.searchParams.get("refresh") === "true")
      return route.fulfill({ status: 504, json: { error: "季度查询超时" } });
    if (url.pathname.endsWith("/37/preview"))
      return route.fulfill({
        json: { name: "放映厅", releaseGroups: [group] },
      });
    if (url.pathname.endsWith("/37/groups/7/resources"))
      return route.fulfill({ json: { resources: [release(1)] } });
    return route.fulfill({ status: 500 });
  });
  await button(page, "刷新当前内容").click();
  await expect(page.getByText(/季度查询超时/)).toBeVisible();
  await expect(button(page, "查看 星空日记 详情")).toBeVisible();
  await button(page, "剧场版，1 部").click();
  await button(page, "查看 放映厅 详情").click();
  await button(page, "查看 夜空组 的资源").click();
  await expect(button(page, "订阅字幕组 夜空组")).toHaveCount(0);
  await button(page, "下载资源 星空日记 第 1 话").click();
  await expect(page.getByRole("combobox", { name: "资源类型" })).toHaveText(
    "剧场版"
  );
  await button(page, "取消").click();
});

test("空目录提供跨源同名搜索，点击前不会访问另一来源", async ({ page }) => {
  const other: string[] = [];
  await openSchedule(page, async (route, url) => {
    if (url.pathname.endsWith("/36/preview")) {
      return route.fulfill({ json: { name: "未开播", releaseGroups: [] } });
    }
    if (url.pathname.includes("/anibt/"))
      other.push(url.searchParams.get("q") ?? "");
    if (url.pathname.endsWith("/anibt/search")) {
      return route.fulfill({
        json: {
          bangumis: [{ bgmID: "107", name: "未开播 新译", weekday: 1 }],
          bangumiTotal: 1,
          resources: [],
          resourceTotal: 0,
          resourcePage: 1,
          resourcePageSize: 20,
        },
      });
    }
    return route.fulfill({ status: 500 });
  });
  await button(page, "查看 未开播 详情").click();
  const switchSource = button(page, "在 AniBT 搜索同名番剧");
  await expect(switchSource).toBeVisible();
  expect(other).toEqual([]);
  await switchSource.click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "查看 未开播 新译 详情")).toBeVisible();
  expect(other).toEqual(["未开播"]);
});

test("刷新搜索结果会同步更新其他页，普通翻页仍使用缓存", async ({ page }) => {
  const requests: string[] = [];
  let offset = 0;
  await openSchedule(page, async (route, url) => {
    const current = Number(url.searchParams.get("page"));
    const refresh = url.searchParams.get("refresh") === "true";
    if (refresh) offset = 1;
    requests.push(`${current}${refresh ? "!" : ""}`);
    return route.fulfill({
      json: {
        bangumis: [],
        bangumiTotal: 0,
        resources: [release(3 - current + offset)],
        resourceTotal: 2,
        resourcePage: current,
        resourcePageSize: 1,
      },
    });
  });
  const field = page.getByLabel("搜索番剧和资源");
  await field.fill("夜空组");
  await field.press("Enter");
  await button(page, "下一页").click();
  await expect(button(page, "下载资源 星空日记 第 1 话")).toBeVisible();
  await button(page, "上一页").click();
  await button(page, "刷新当前内容").click();
  await expect(button(page, "下载资源 星空日记 第 3 话")).toBeVisible();
  await button(page, "下一页").click();
  await expect(button(page, "下载资源 星空日记 第 2 话")).toBeVisible();
  expect(requests).toEqual(["1", "2", "1!", "2"]);
});

test("从订阅管理返回会核对角标与目录，复用已展开的分组资源", async ({
  page,
}) => {
  let subscribed = false;
  let tables = 0;
  await seedAuthenticatedSession(page);
  await page.route("**/apis/v1/bangumis/base**", (route) =>
    route.fulfill({ json: [] })
  );
  await page.route("**/apis/v1/discovery/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith("/bangumis"))
      return route.fulfill({
        json: [{ ...schedule[0], subscribedGroupCount: subscribed ? 1 : 0 }],
      });
    if (url.pathname.endsWith("/preview"))
      return route.fulfill({
        json: {
          name: "星空日记",
          releaseGroups: [
            {
              ...group,
              subscribed,
              subscriptionID: subscribed ? "sub" : undefined,
            },
          ],
        },
      });
    tables++;
    return route.fulfill({ json: { resources: [release(1)] } });
  });
  await page.goto("/discover");
  const action = button(page, "为 星空日记 选择字幕组");
  const expand = button(page, "查看 夜空组 的资源");
  const row = button(page, "下载资源 星空日记 第 1 话");
  await button(page, "星期一，1 部").click();
  await expect(action).toHaveText("选择字幕组");
  await action.click();
  await expect(button(page, "订阅字幕组 夜空组")).toBeVisible();
  await expand.click();
  await expect(row).toBeVisible();
  await page.keyboard.press("Escape");
  await page.getByRole("link", { name: "订阅管理" }).click();
  subscribed = true;
  await page.getByRole("link", { name: "发现" }).click();
  await button(page, "星期一，1 部").click();
  await expect(action).toHaveText("已订阅 1 组");
  await action.click();
  await expect(button(page, "查看 夜空组 的订阅")).toBeVisible();
  await expand.click();
  await expect(row).toBeVisible();
  expect(tables).toBe(1);
});
