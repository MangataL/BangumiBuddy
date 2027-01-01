import { expect, test } from "@playwright/test";
import type {
  AddSubtitlesResponse,
  DownloadTask,
  ListDirsResp,
  MagnetTransferResult,
  PreviewAddSubtitlesResponse,
} from "../src/api/magnet";
import { seedAuthenticatedSession } from "./helpers/auth";

const singleDirTask: DownloadTask = {
  taskID: "task-single-dir",
  createdAt: "2026-12-17T10:00:00Z",
  status: "init success",
  downloadType: "tv",
  magnetLink: "magnet:?xt=urn:btih:1111111111111111111111111111111111111111",
  downloadStatus: "downloaded",
  downloadStatusDetail: "",
  downloadSpeed: 0,
  progress: 100,
  mediaCandidates: ["Show.01.mkv"],
  transferableFiles: ["Show.01.mkv"],
  meta: {
    tmdbID: 1001,
    chineseName: "测试番剧",
    year: "2026",
    releaseGroup: "Nekomoe",
  },
  torrent: {
    name: "Show.Season1",
    hash: "1111111111111111111111111111111111111111",
    size: 1024 * 1024 * 500,
    files: [
      {
        fileName: "Show.01.mkv",
        season: 1,
        episode: 1,
        media: true,
        download: true,
        linkFile: "/library/测试番剧/Season 1/S01E01.mkv",
      },
    ],
  },
};

const multiDirTask: DownloadTask = {
  ...singleDirTask,
  taskID: "task-multi-dir",
  mediaCandidates: ["Season 1/Show.S01E01.mkv", "Specials/Show.SP01.mkv"],
  transferableFiles: ["Season 1/Show.S01E01.mkv", "Specials/Show.SP01.mkv"],
  meta: {
    ...singleDirTask.meta,
    chineseName: "多目录番剧",
  },
  torrent: {
    ...singleDirTask.torrent,
    name: "MultiDir.Show",
    files: [
      {
        fileName: "Season 1/Show.S01E01.mkv",
        season: 1,
        episode: 1,
        media: true,
        download: true,
        linkFile: "/library/多目录番剧/Season 1/S01E01.mkv",
      },
      {
        fileName: "Specials/Show.SP01.mkv",
        season: 0,
        episode: 1,
        media: true,
        download: true,
        linkFile: "/library/多目录番剧/Season 0/S00E01.mkv",
      },
    ],
  },
};

const dirsResponse: ListDirsResp = {
  dirs: [
    {
      path: "/downloads/subs",
      name: "subs",
      hasDir: false,
      subtitleCount: 2,
    },
  ],
  files: [],
  filePathSplit: "/",
  fileRoots: ["/"],
};

test.describe("磁力任务字幕上传与转移", () => {
  test.beforeEach(async ({ page }) => {
    await seedAuthenticatedSession(page);

    await page.route("**/apis/v1/config/download/manager", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          tvSavePath: "/downloads/tv",
          movieSavePath: "/downloads/movie",
        }),
      });
    });

    await page.route("**/apis/v1/utils/dirs**", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(dirsResponse),
      });
    });
  });

  test("本地上传字幕、预览覆盖提示并一步同步入库", async ({ page }) => {
    let previewPayload: Record<string, unknown> | null = null;
    let uploadContentType = "";
    let uploadBodyText = "";
    let transferPayload: Record<string, unknown> | null = null;

    await page.route("**/apis/v1/magnets?*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          tasks: [singleDirTask],
          total: 1,
        }),
      });
    });

    await page.route("**/apis/v1/magnets/task-single-dir", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(singleDirTask),
      });
    });

    await page.route(
      "**/apis/v1/magnets/task-single-dir/subtitles/preview",
      async (route) => {
        previewPayload = route.request().postDataJSON() as Record<
          string,
          unknown
        >;
        const previewBody: PreviewAddSubtitlesResponse = {
          subtitleFiles: {
            "ep01.sc.ass": {
              subtitleFile: "ep01.sc.ass",
              newFileName: "Show.01.sc.ass",
              targetPath: "/downloads/tv/Show/Show.01.sc.ass",
              targetRelPath: "Show.01.sc.ass",
              mediaFileName: "Show.01.mkv",
              mediaFilePath: "Show.01.mkv",
              targetExists: false,
            },
            "ep01.tc.srt": {
              subtitleFile: "ep01.tc.srt",
              newFileName: "Show.01.tc.srt",
              targetPath: "/downloads/tv/Show/Show.01.tc.srt",
              targetRelPath: "Show.01.tc.srt",
              mediaFileName: "Show.01.mkv",
              mediaFilePath: "Show.01.mkv",
              targetExists: true,
            },
          },
        };
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(previewBody),
        });
      }
    );

    await page.route(
      "**/apis/v1/magnets/task-single-dir/subtitles/upload",
      async (route) => {
        uploadContentType = route.request().headers()["content-type"] ?? "";
        uploadBodyText = route.request().postData() ?? "";
        const uploadResp: AddSubtitlesResponse = {
          successCount: 2,
          succeededSources: ["ep01.sc.ass", "ep01.tc.srt"],
          failedDetails: {},
        };
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(uploadResp),
        });
      }
    );

    await page.route(
      "**/apis/v1/magnets/task-single-dir/transfer",
      async (route) => {
        transferPayload = route.request().postDataJSON() as Record<
          string,
          unknown
        >;
        const transferResp: MagnetTransferResult = {
          succeeded: ["Show.01.mkv"],
          skipped: [],
          failed: [],
        };
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(transferResp),
        });
      }
    );

    await page.goto("/download");
    await page.getByText("测试番剧").click();
    await expect(page.getByRole("button", { name: "转移字幕" })).toBeVisible();

    await page.getByRole("button", { name: "转移字幕" }).click();

    const subtitleDialog = page.getByRole("dialog", { name: /字幕转移助手/ });
    await expect(
      subtitleDialog.getByRole("button", { name: /本地上传/ })
    ).toBeVisible();
    await expect(subtitleDialog.getByText("已选目标: 根目录")).toBeVisible();

    const fileInput = subtitleDialog.locator('input[type="file"]');
    await fileInput.setInputFiles([
      {
        name: "ep01.sc.ass",
        mimeType: "text/plain",
        buffer: Buffer.from(
          "[Script Info]\nTitle: E2E\n[Events]\nDialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,你好\n"
        ),
      },
      {
        name: "ep01.tc.srt",
        mimeType: "text/plain",
        buffer: Buffer.from("1\n00:00:00,000 --> 00:00:02,000\n你好\n"),
      },
      {
        name: "ignored.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("not a subtitle"),
      },
    ]);

    await expect(page.getByText("ep01.sc.ass")).toBeVisible();
    await expect(page.getByText("ep01.tc.srt")).toBeVisible();
    await expect(page.getByText("ignored.txt")).toHaveCount(0);

    await page.getByRole("button", { name: "生成预览" }).click();

    await expect(
      subtitleDialog.getByText("Show.01.sc.ass", { exact: true })
    ).toBeVisible();
    await expect(
      subtitleDialog.getByText("Show.01.tc.srt", { exact: true })
    ).toBeVisible();
    await expect(subtitleDialog.getByText("将覆盖已有字幕")).toBeVisible();
    await expect(subtitleDialog.getByLabel("同时同步到媒体库")).toBeChecked();
    await expect(subtitleDialog.getByLabel("保留原字幕")).toHaveCount(0);

    expect(previewPayload).toMatchObject({
      subtitleFileNames: ["ep01.sc.ass", "ep01.tc.srt"],
      dstPath: "",
    });

    await page.getByRole("button", { name: /确认转移/ }).click();

    await expect(page.getByText("字幕转移并同步入库完成")).toBeVisible();
    expect(uploadContentType).toContain("multipart/form-data");
    expect(uploadBodyText).toContain("Show.01.sc.ass");
    expect(uploadBodyText).toContain("Show.01.tc.srt");
    expect(transferPayload).toEqual({ fileNames: ["Show.01.mkv"] });
  });

  test("多目录任务默认不自动选中目标目录，切换服务器目录模式展示保留原字幕开关", async ({
    page,
  }) => {
    await page.route("**/apis/v1/magnets?*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          tasks: [multiDirTask],
          total: 1,
        }),
      });
    });

    await page.route("**/apis/v1/magnets/task-multi-dir", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(multiDirTask),
      });
    });

    await page.goto("/download");
    await page.getByText("多目录番剧").click();
    await page.getByRole("button", { name: "转移字幕" }).click();

    const subtitleDialog = page.getByRole("dialog", { name: /字幕转移助手/ });
    await expect(subtitleDialog.getByText("已选目标: 根目录")).toHaveCount(0);

    const fileInput = subtitleDialog.locator('input[type="file"]');
    await fileInput.setInputFiles([
      {
        name: "ep01.sc.ass",
        mimeType: "text/plain",
        buffer: Buffer.from("[Script Info]\nTitle: MultiDir\n"),
      },
    ]);

    const previewButton = subtitleDialog.getByRole("button", {
      name: "生成预览",
    });
    await expect(previewButton).toBeDisabled();

    await subtitleDialog.getByText("Season 1").click();
    await expect(previewButton).toBeEnabled();

    await subtitleDialog.getByRole("button", { name: /服务器目录/ }).click();
    await expect(subtitleDialog.getByText("subs")).toBeVisible();
  });

  test("快速切换服务器目录时只显示最终路径的字幕文件", async ({ page }) => {
    await page.route("**/apis/v1/magnets?*", route =>
      route.fulfill({ json: { tasks: [singleDirTask], total: 1 } }));
    await page.route("**/apis/v1/magnets/task-single-dir", route =>
      route.fulfill({ json: singleDirTask }));
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    let completed!: () => void;
    const finished = new Promise<void>(resolve => { completed = resolve; });
    await page.route("**/apis/v1/utils/dirs**", async route => {
      const path = new URL(route.request().url()).searchParams.get("path");
      if (path === "/downloads/tv") return route.fallback();
      if (path === "/downloads") await held;
      const name = path === "/" ? "根目录字幕.ass" : "过期字幕.ass";
      try {
        await route.fulfill({ json: {
          ...dirsResponse, dirs: [], files: [{ name, path: "/" + name, size: 512 }],
        } });
      } finally {
        if (path === "/downloads") completed();
      }
    });
    await page.goto("/download");
    await page.getByText("测试番剧", { exact: true }).click();
    await page.getByRole("button", { name: "转移字幕" }).click();
    const dialog = page.getByRole("dialog", { name: /字幕转移助手/ });
    await dialog.getByRole("button", { name: /服务器目录/ }).click();
    await expect(dialog.getByText("subs")).toBeVisible();
    const delayed = page.waitForRequest(request =>
      new URL(request.url()).searchParams.get("path") === "/downloads");
    await dialog.getByRole("button", { name: "downloads", exact: true }).click();
    await delayed;
    try {
      await dialog.getByRole("button", { name: "/", exact: true }).click();
      await expect(dialog.getByText("根目录字幕.ass")).toBeVisible();
    } finally {
      release();
    }
    await finished;
    await page.waitForLoadState("networkidle");
    await expect(dialog.getByText("根目录字幕.ass")).toBeVisible({ timeout: 1500 });
    await expect(dialog.getByText("过期字幕.ass")).toHaveCount(0);
  });
});
