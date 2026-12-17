// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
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
  it("过滤不支持文件、替换同名文件并校验大小上限", () => {
    const first = makeFile("ep01.sc.ass", 1024);
    const zip = makeFile("subs.zip", 1024);
    const font = makeFile("font.ttf", 1024);
    const tooBig = makeFile("huge.ass", MAX_SUBTITLE_FILE_SIZE + 1);

    const r1 = mergeSubtitleFiles([], [first, zip, font, tooBig]);
    expect(r1.files.map((f) => f.name)).toEqual(["ep01.sc.ass"]);
    expect(r1.ignoredCount).toBe(2);
    expect(r1.oversizedFiles).toEqual(["huge.ass"]);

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

    // 下载中置灰同步选项
    const syncCheckbox = screen.getByRole("checkbox", {
      name: /同时同步到媒体库/,
    });
    expect(syncCheckbox.hasAttribute("disabled")).toBe(true);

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
});
