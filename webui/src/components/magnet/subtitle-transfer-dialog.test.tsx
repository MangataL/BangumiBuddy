// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { AxiosError, AxiosHeaders } from "axios";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Toaster } from "sonner";
import magnetAPI, { type TorrentFile } from "@/api/magnet";
import { configAPI } from "@/api/config";
import {
  MAX_SUBTITLE_FILE_SIZE,
  mergeSubtitleFiles,
} from "./local-subtitle-uploader";
import {
  SubtitleTransferDialog,
  detectSingleMediaDirectory,
} from "./subtitle-transfer-dialog";

vi.mock("@/hooks/useMobile", () => ({ useMobile: () => false }));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function makeFile(name: string, size = 100): File {
  const file = new File(["x"], name, { type: "text/plain" });
  Object.defineProperty(file, "size", { value: size });
  return file;
}

describe("mergeSubtitleFiles", () => {
  it("过滤不支持文件与空文件、替换同名文件并校验大小上限", () => {
    const first = makeFile("ep01.sc.ass", 1024);
    const zip = makeFile("subs.zip", 1024);
    const font = makeFile("font.ttf", 1024);
    const empty = makeFile("empty.ass", 0);
    const tooBig = makeFile("huge.ass", MAX_SUBTITLE_FILE_SIZE + 1);

    const r1 = mergeSubtitleFiles([], [first, zip, font, empty, tooBig]);
    expect(r1.files.map((f) => f.name)).toEqual(["ep01.sc.ass"]);
    expect(r1.ignoredCount).toBe(2);
    expect(r1.emptyFiles).toEqual(["empty.ass"]);
    expect(r1.oversizedFiles).toEqual(["huge.ass"]);

    // 同名空文件不能替换已有有效文件
    const rEmptyReplace = mergeSubtitleFiles(r1.files, [makeFile("ep01.sc.ass", 0)]);
    expect(rEmptyReplace.files[0].size).toBe(1024);
    expect(rEmptyReplace.emptyFiles).toEqual(["ep01.sc.ass"]);

    const updated = makeFile("ep01.sc.ass", 2048);
    const r2 = mergeSubtitleFiles(r1.files, [updated]);
    expect(r2.files).toHaveLength(1);
    expect(r2.files[0].size).toBe(2048);
    expect(r2.replacedNames).toEqual(["ep01.sc.ass"]);

    // 校验总大小 50MB 上限
    const chunk = Array.from({ length: 6 }, (_, i) =>
      makeFile(`ep0${i + 2}.ass`, 9 * 1024 * 1024)
    );
    const r3 = mergeSubtitleFiles(r2.files, chunk);
    expect(r3.totalExceeded).toBe(true);
    expect(r3.files.length).toBeLessThan(7);
  });
});

describe("detectSingleMediaDirectory", () => {
  it("单目录自动选中，多目录返回 null", () => {
    const singleDirFiles: TorrentFile[] = [
      { fileName: "Season 1/01.mkv", season: 1, episode: 1, media: true, download: true, linkFile: "" },
      { fileName: "Season 1/02.mkv", season: 1, episode: 2, media: true, download: true, linkFile: "" },
      { fileName: "Extras/readme.txt", season: 0, episode: 0, media: false, download: true, linkFile: "" },
    ];
    expect(detectSingleMediaDirectory(singleDirFiles)).toBe("Season 1");

    const multiDirFiles: TorrentFile[] = [
      ...singleDirFiles,
      { fileName: "SP/ova.mkv", season: 0, episode: 1, media: true, download: true, linkFile: "" },
    ];
    expect(detectSingleMediaDirectory(multiDirFiles)).toBeNull();
  });
});

describe("SubtitleTransferDialog", () => {
  const tvFiles: TorrentFile[] = [
    { fileName: "Season 1/Show - 01.mkv", season: 1, episode: 1, media: true, download: true, linkFile: "" },
    { fileName: "Season 1/Show - 02.mkv", season: 1, episode: 2, media: true, download: true, linkFile: "" },
  ];

  it("本地上传字幕 -> 预览覆盖提示 -> 一步写入并同步媒体库", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);

    const previewSpy = vi
      .spyOn(magnetAPI, "previewAddSubtitles")
      .mockResolvedValue({
        subtitleFiles: {
          "ep01.sc.ass": {
            subtitleFile: "ep01.sc.ass",
            newFileName: "Show - 01.sc.ass",
            targetPath: "/downloads/Season 1/Show - 01.sc.ass",
            targetRelPath: "Season 1/Show - 01.sc.ass",
            mediaFileName: "Show - 01.mkv",
            mediaFilePath: "Season 1/Show - 01.mkv",
            targetExists: true,
          },
        },
      });
    const uploadSpy = vi
      .spyOn(magnetAPI, "uploadSubtitles")
      .mockResolvedValue({
        successCount: 1,
        succeededSources: ["ep01.sc.ass"],
        failedDetails: {},
      });
    const onTransfer = vi.fn().mockResolvedValue({
      succeeded: ["Season 1/Show - 01.mkv"],
      skipped: [],
      failed: [],
    });
    const onSuccess = vi.fn();
    const onOpenChange = vi.fn();

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={onOpenChange}
          taskID="task-1"
          torrentFiles={tvFiles}
          downloadType="tv"
          transferableNames={new Set(["Season 1/Show - 01.mkv", "Season 1/Show - 02.mkv"])}
          onTransfer={onTransfer}
          onSuccess={onSuccess}
        />
      </>
    );

    // 单目录自动预选 Season 1
    expect(await screen.findByText(/已选目标: Season 1/)).toBeTruthy();

    const fileInput = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement;
    const subFile = makeFile("ep01.sc.ass", 512);
    fireEvent.change(fileInput, { target: { files: [subFile] } });

    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));

    await waitFor(() =>
      expect(previewSpy).toHaveBeenCalledWith(
        "task-1",
        expect.objectContaining({
          subtitleFileNames: ["ep01.sc.ass"],
          dstPath: "Season 1",
        })
      )
    );

    // 显示覆盖标记，本地上传模式下不显示“保留原字幕”
    expect(await screen.findByText("将覆盖已有字幕")).toBeTruthy();
    expect(screen.queryByText("保留原字幕")).toBeNull();
    const syncCheckbox = screen.getByRole("checkbox", {
      name: /同时同步到媒体库/,
    });
    expect(syncCheckbox.getAttribute("data-state")).toBe("checked");

    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));

    await waitFor(() =>
      expect(uploadSpy).toHaveBeenCalledWith("task-1", [
        { file: subFile, targetRelPath: "Season 1/Show - 01.sc.ass" },
      ])
    );
    await waitFor(() =>
      expect(onTransfer).toHaveBeenCalledWith(["Season 1/Show - 01.mkv"])
    );
    expect(onSuccess).toHaveBeenCalled();
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("检测目标冲突互斥单选，且下载中禁用同步媒体库", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);

    vi.spyOn(magnetAPI, "previewAddSubtitles").mockResolvedValue({
      subtitleFiles: {
        "a01.ass": {
          subtitleFile: "a01.ass",
          newFileName: "Show - 01.ass",
          targetPath: "/downloads/Season 1/Show - 01.ass",
          targetRelPath: "Season 1/Show - 01.ass",
          mediaFileName: "Show - 01.mkv",
          mediaFilePath: "Season 1/Show - 01.mkv",
        },
        "b01.ass": {
          subtitleFile: "b01.ass",
          newFileName: "Show - 01.ass",
          targetPath: "/downloads/Season 1/Show - 01.ass",
          targetRelPath: "Season 1/Show - 01.ass",
          mediaFileName: "Show - 01.mkv",
          mediaFilePath: "Season 1/Show - 01.mkv",
        },
      },
    });
    const uploadSpy = vi
      .spyOn(magnetAPI, "uploadSubtitles")
      .mockResolvedValue({
        successCount: 1,
        succeededSources: ["a01.ass"],
        failedDetails: {},
      });
    const onTransfer = vi.fn();

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-1"
          torrentFiles={tvFiles}
          downloadType="tv"
          transferDisabled
          isDownloading
          transferHint="下载完成后可转移"
          transferableNames={new Set()}
          onTransfer={onTransfer}
        />
      </>
    );

    const fileInput = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement;
    fireEvent.change(fileInput, {
      target: { files: [makeFile("a01.ass"), makeFile("b01.ass")] },
    });

    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));

    expect(
      (await screen.findAllByText(/多个字幕重命名后目标路径冲突/)).length
    ).toBe(2);

    // 下载中置灰同步选项并显示自动入库文案
    const syncCheckbox = screen.getByRole("checkbox", {
      name: /同时同步到媒体库/,
    });
    expect(syncCheckbox.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText(/视频下载完成后将随任务自动入库/)).toBeTruthy();

    // 冲突项默认都未勾选，勾选其中一个后另一个互斥取消
    const boxA = document.getElementById("a01.ass") as HTMLButtonElement;
    const boxB = document.getElementById("b01.ass") as HTMLButtonElement;
    expect(boxA.getAttribute("data-state")).toBe("unchecked");
    expect(boxB.getAttribute("data-state")).toBe("unchecked");

    fireEvent.click(boxB);
    expect(boxB.getAttribute("data-state")).toBe("checked");
    fireEvent.click(boxA);
    expect(boxA.getAttribute("data-state")).toBe("checked");
    expect(boxB.getAttribute("data-state")).toBe("unchecked");

    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));
    await waitFor(() => expect(uploadSpy).toHaveBeenCalledTimes(1));
    expect(onTransfer).not.toHaveBeenCalled();
  });

  it("多目录未选时根目录不高亮，拖拽过滤非字幕并提示，全部失败时显示修正引导", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);
    vi.spyOn(magnetAPI, "previewAddSubtitles").mockResolvedValue({
      subtitleFiles: {
        "ep99.ass": {
          subtitleFile: "ep99.ass",
          error: "未找到第 99 集媒体文件",
        },
      },
    });

    const multiDirFiles: TorrentFile[] = [
      ...tvFiles,
      { fileName: "SP/ova.mkv", season: 0, episode: 1, media: true, download: true, linkFile: "" },
    ];

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-multi"
          torrentFiles={multiDirFiles}
          downloadType="tv"
        />
      </>
    );

    const rootNode = (await screen.findByText("根目录")).closest("div");
    expect(rootNode?.className).not.toContain("bg-blue-500/10");
    expect(
      (screen.getByRole("button", { name: /生成预览/ }) as HTMLButtonElement)
        .disabled
    ).toBe(true);

    // 真实拖拽过滤不支持的压缩包并保留有效字幕
    const dropZone = screen.getByRole("button", {
      name: /拖拽字幕文件到此处/,
    });
    fireEvent.drop(dropZone, {
      dataTransfer: {
        files: [makeFile("ep99.ass", 200), makeFile("pack.zip", 200)],
      },
    });
    expect(await screen.findByText(/已忽略不支持的文件/)).toBeTruthy();

    // 选择 Season 1 后生成预览，全部匹配失败时展示修正引导
    fireEvent.click(screen.getByText("Season 1"));
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
    expect(
      await screen.findByText(/当前没有可转移的有效匹配项/)
    ).toBeTruthy();
    expect(screen.getByText("未找到第 99 集媒体文件")).toBeTruthy();
  });

  it("异步预览中途切换来源页签时丢弃过期响应", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);
    vi.spyOn(magnetAPI, "listDirs").mockResolvedValue({
      dirs: [],
      files: [],
      filePathSplit: "/",
      fileRoots: ["/"],
    });

    let resolvePreview!: (v: {
      subtitleFiles: Record<string, { subtitleFile: string; newFileName: string; targetPath: string; targetRelPath: string }>;
    }) => void;
    vi.spyOn(magnetAPI, "previewAddSubtitles").mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolvePreview = resolve;
        })
    );

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-1"
          torrentFiles={tvFiles}
          downloadType="tv"
        />
      </>
    );

    const fileInput = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement;
    fireEvent.change(fileInput, { target: { files: [makeFile("ep01.ass")] } });
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));

    // 预览返回前切换来源页签
    fireEvent.click(screen.getByRole("button", { name: /服务器目录/ }));
    await act(async () => {
      resolvePreview({
        subtitleFiles: {
          "ep01.ass": {
            subtitleFile: "ep01.ass",
            newFileName: "Show - 01.ass",
            targetPath: "/downloads/Season 1/Show - 01.ass",
            targetRelPath: "Season 1/Show - 01.ass",
          },
        },
      });
    });

    // 应停留在选择页，不被旧响应切入预览页
    expect(screen.queryByText("转移预览与确认")).toBeNull();
  });

  it("部分写入失败、同步失败与缺字警告同时呈现，且正确提示 413 错误", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);
    vi.spyOn(magnetAPI, "previewAddSubtitles").mockResolvedValue({
      subtitleFiles: {
        "ep01.ass": {
          subtitleFile: "ep01.ass",
          newFileName: "Show - 01.ass",
          targetPath: "/downloads/Season 1/Show - 01.ass",
          targetRelPath: "Season 1/Show - 01.ass",
          mediaFileName: "Show - 01.mkv",
          mediaFilePath: "Season 1/Show - 01.mkv",
        },
        "ep02.ass": {
          subtitleFile: "ep02.ass",
          newFileName: "Show - 02.ass",
          targetPath: "/downloads/Season 1/Show - 02.ass",
          targetRelPath: "Season 1/Show - 02.ass",
          mediaFileName: "Show - 02.mkv",
          mediaFilePath: "Season 1/Show - 02.mkv",
        },
      },
    });

    const uploadSpy = vi
      .spyOn(magnetAPI, "uploadSubtitles")
      .mockRejectedValueOnce(
        new AxiosError("too large", "ERR_BAD_REQUEST", undefined, undefined, {
          status: 413,
          statusText: "Payload Too Large",
          data: {},
          headers: new AxiosHeaders(),
          config: { headers: new AxiosHeaders() },
        })
      )
      .mockResolvedValueOnce({
        successCount: 1,
        succeededSources: ["ep01.ass"],
        failedDetails: { "ep02.ass": "磁盘空间不足" },
      });

    const onTransfer = vi.fn().mockResolvedValue({
      succeeded: [],
      skipped: [],
      failed: [{ fileName: "Season 1/Show - 01.mkv", message: "目标权限不足" }],
      warning: "缺少字体 FancyFont",
    });

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-1"
          torrentFiles={tvFiles}
          downloadType="tv"
          transferableNames={new Set(["Season 1/Show - 01.mkv"])}
          onTransfer={onTransfer}
        />
      </>
    );

    const fileInput = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement;
    fireEvent.change(fileInput, {
      target: { files: [makeFile("ep01.ass"), makeFile("ep02.ass")] },
    });
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
    await screen.findByText("转移预览与确认");

    // 首次提交遇 413
    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));
    expect(
      await screen.findByText(/超出服务器上传体积限制，请分批上传/)
    ).toBeTruthy();

    // 再次提交返回部分写失败 + 同步失败 + 缺字警告，全部信息同时呈现
    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));
    await waitFor(() => expect(uploadSpy).toHaveBeenCalledTimes(2));
    const desc = await screen.findByText(/磁盘空间不足/);
    expect(desc.textContent).toContain("目标权限不足");
    expect(desc.textContent).toContain("缺少字体 FancyFont");
  });

  it("修改识别参数使进行中预览失效；上传模式拦截扩展层级 0 而服务器目录保留兼容；同步 504 保留写入结果与后台提示", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);
    vi.spyOn(magnetAPI, "listDirs").mockResolvedValue({
      dirs: [],
      files: [{ path: "/downloads/tv/Show - 01.ass", name: "Show - 01.ass", size: 200 }],
      filePathSplit: "/",
      fileRoots: ["/"],
    });

    let resolveOffsetPreview!: (v: {
      subtitleFiles: Record<string, { subtitleFile: string; newFileName: string; targetPath: string; targetRelPath: string; mediaFileName?: string; mediaFilePath?: string }>;
    }) => void;
    const previewSpy = vi
      .spyOn(magnetAPI, "previewAddSubtitles")
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveOffsetPreview = resolve;
          })
      )
      .mockResolvedValue({
        subtitleFiles: {
          "/downloads/tv/Show - 01.ass": {
            subtitleFile: "/downloads/tv/Show - 01.ass",
            newFileName: "Show - 01.ass",
            targetPath: "/downloads/Season 1/Show - 01.ass",
            targetRelPath: "Season 1/Show - 01.ass",
            mediaFileName: "Show - 01.mkv",
            mediaFilePath: "Season 1/Show - 01.mkv",
          },
        },
      });
    vi.spyOn(magnetAPI, "addSubtitles").mockResolvedValue({
      successCount: 1,
      succeededSources: ["/downloads/tv/Show - 01.ass"],
      failedDetails: {},
    });
    const onTransfer = vi.fn().mockRejectedValue(
      new AxiosError("timeout", "ERR_BAD_RESPONSE", undefined, undefined, {
        status: 504,
        statusText: "Gateway Timeout",
        data: {},
        headers: new AxiosHeaders(),
        config: { headers: new AxiosHeaders() },
      })
    );

    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-1"
          torrentFiles={tvFiles}
          downloadType="tv"
          transferableNames={new Set(["Season 1/Show - 01.mkv"])}
          onTransfer={onTransfer}
        />
      </>
    );

    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(fileInput, { target: { files: [makeFile("ep01.ass")] } });

    // 1. 发起预览后修改集数偏移，旧响应应被丢弃
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
    const offsetInput = screen.getByPlaceholderText("0");
    fireEvent.change(offsetInput, { target: { value: "1" } });
    await act(async () => {
      resolveOffsetPreview({
        subtitleFiles: {
          "ep01.ass": {
            subtitleFile: "ep01.ass",
            newFileName: "Show - 01.ass",
            targetPath: "/downloads/Season 1/Show - 01.ass",
            targetRelPath: "Season 1/Show - 01.ass",
          },
        },
      });
    });
    expect(screen.queryByText("转移预览与确认")).toBeNull();

    // 2. 本地上传模式输入扩展层级 0 被拦截
    const extInputs = screen.getAllByPlaceholderText("自动");
    const extLevelInput = extInputs[extInputs.length - 1];
    fireEvent.change(extLevelInput, { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
    expect(await screen.findByText(/扩展层级无效/)).toBeTruthy();
    expect(previewSpy).toHaveBeenCalledTimes(1);

    // 3. 切到服务器目录后，扩展层级 0 允许发起预览；确认后同步遇 504 同时保留写入数与后台处理提示
    fireEvent.click(screen.getByRole("button", { name: /服务器目录/ }));
    fireEvent.click(await screen.findByText("Show - 01.ass"));
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
    await screen.findByText("转移预览与确认");
    expect(previewSpy).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));
    const timeoutMsg = await screen.findByText(/同步媒体库耗时较长，后台可能仍在处理/);
    expect(timeoutMsg.textContent).toContain("已写入下载目录 1 个字幕");
  });

  it("下载中任务仅匹配未选中下载的视频（含草稿勾选但未保存）时，确认页与写入反馈均不承诺自动入库", async () => {
    vi.spyOn(configAPI, "getDownloadManagerConfig").mockResolvedValue({
      tvSavePath: "/downloads/tv",
      movieSavePath: "/downloads/movie",
    } as never);
    vi.spyOn(magnetAPI, "previewAddSubtitles").mockResolvedValue({
      subtitleFiles: {
        "ep02.ass": {
          subtitleFile: "ep02.ass",
          newFileName: "Show - 02.ass",
          targetPath: "/downloads/Season 1/Show - 02.ass",
          targetRelPath: "Season 1/Show - 02.ass",
          mediaFileName: "Show - 02.mkv",
          mediaFilePath: "Season 1/Show - 02.mkv",
        },
      },
    });
    vi.spyOn(magnetAPI, "uploadSubtitles").mockResolvedValue({
      successCount: 1,
      succeededSources: ["ep02.ass"],
      failedDetails: {},
    });

    // 模拟详情页草稿把第 2 集勾选为 download:true，但已保存快照里只有第 1 集勾选下载
    render(
      <>
        <Toaster />
        <SubtitleTransferDialog
          open
          onOpenChange={() => {}}
          taskID="task-1"
          torrentFiles={tvFiles}
          savedDownloadedFiles={["Season 1/Show - 01.mkv"]}
          downloadType="tv"
          transferDisabled
          isDownloading
          transferHint="下载完成后可转移"
          transferableNames={new Set()}
        />
      </>
    );

    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(fileInput, { target: { files: [makeFile("ep02.ass")] } });
    fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));

    // 确认页按已保存快照判定：明确提示未选中下载，绝不承诺“将随任务自动入库”
    expect(await screen.findByText(/关联视频未选中下载（不会自动入库）/)).toBeTruthy();
    expect(screen.queryByText(/视频下载完成后将随任务自动入库/)).toBeNull();

    // 写入后的反馈同样提示未选中下载（不会自动入库），而非正在下载中
    fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));
    const toastDesc = await screen.findByText(/未选中下载（不会自动入库）：Show - 02\.mkv/);
    expect(toastDesc.textContent).not.toContain("正在下载中");
  });
});
