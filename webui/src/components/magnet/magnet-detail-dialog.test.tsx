// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Toaster } from "sonner";
import magnetAPI, { type DownloadTask, TaskStatusSet } from "@/api/magnet";
import { MagnetDetailDialog } from "./magnet-detail-dialog";

vi.mock("@/hooks/useMobile", () => ({ useMobile: () => false }));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function task(id: string): DownloadTask {
  return {
    mediaCandidates: [id + ".mkv"], transferableFiles: [id + ".mkv"],
    taskID: id, status: TaskStatusSet.InitSuccess, downloadType: "tv",
    downloadStatus: "downloaded", downloadStatusDetail: "", downloadSpeed: 0, progress: 1,
    magnetLink: "", createdAt: "2026-01-01T00:00:00Z",
    meta: { releaseGroup: "", tmdbID: 0, year: "", chineseName: id },
    torrent: {
      hash: id, name: id, size: 42,
      files: [{ fileName: id + ".mkv", media: true, download: true, linkFile: "", season: 1, episode: 1 }],
    },
  };
}

it.each(["成功", "失败"])("切换任务后忽略上次详情的迟到%s响应", async (outcome) => {
  let finishA!: () => void;
  const taskB = task("B");
  vi.spyOn(magnetAPI, "getTask")
    .mockImplementationOnce(() => new Promise((resolve, reject) => {
      finishA = () => outcome === "成功" ? resolve(task("A")) : reject(new Error("A 请求失败"));
    }))
    .mockResolvedValue(taskB);
  const transfer = vi.spyOn(magnetAPI, "transferFiles").mockResolvedValue({
    succeeded: ["B.mkv"], skipped: [], failed: [],
  });
  const update = vi.spyOn(magnetAPI, "updateTask").mockResolvedValue();
  const onOpenChange = vi.fn();
  const dialog = (taskID: string, open: boolean) => (
    <MagnetDetailDialog open={open} taskID={taskID} onOpenChange={onOpenChange} />
  );
  const view = render(dialog("A", true));
  view.rerender(dialog("A", false));
  view.rerender(dialog("B", true));
  await screen.findByText("B.mkv");
  await act(async () => finishA());
  expect(onOpenChange).not.toHaveBeenCalled();
  expect(screen.queryByText("A.mkv")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "转移此文件" }));
  fireEvent.click(screen.getByRole("button", { name: "确认转移" }));
  await waitFor(() => expect(transfer).toHaveBeenCalledWith("B", ["B.mkv"]));
  await waitFor(() => expect((screen.getByRole("button", { name: "更新" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "更新" }));
  expect(update).toHaveBeenCalledWith("B", expect.objectContaining({ torrent: taskB.torrent }));
});

it("单文件成功入库仍显示本次字幕缺字警告", async () => {
  const current = task("A");
  current.torrent.files.push({ ...current.torrent.files[0], fileName: "B.mkv", episode: 2 });
  vi.spyOn(magnetAPI, "getTask").mockResolvedValue(current);
  const warning = "字幕子集化警告：缺少字体 Missing Face";
  vi.spyOn(magnetAPI, "transferFiles").mockResolvedValue({
    succeeded: ["A.mkv"], failed: [], skipped: [], warning,
  });
  render(<><Toaster /><MagnetDetailDialog open taskID="A" onOpenChange={() => {}} /></>);
  fireEvent.click((await screen.findAllByRole("button", { name: "转移此文件" }))[0]);
  fireEvent.click(screen.getByRole("button", { name: "确认转移" }));
  expect(await screen.findByText(warning)).toBeTruthy();
});

it("只有已取消入库的旧链接时禁用全部转移", async () => {
  const current = task("A");
  current.torrent.files[0].download = false;
  current.torrent.files[0].linkFile = "/library/A.mkv";
  current.transferableFiles = [];
  vi.spyOn(magnetAPI, "getTask").mockResolvedValue(current);
  render(<MagnetDetailDialog open taskID="A" onOpenChange={() => {}} />);
  const all = await screen.findByRole("button", { name: /转移全部/ });
  expect(all.hasAttribute("disabled")).toBe(true);
  expect(screen.queryByRole("button", { name: /转移此文件/ })).toBeNull();
});

it("目录、全部和重试仅确认下载清单中的已选视频", async () => {
  const current = task("A");
  const video = current.torrent.files[0];
  const files = ["Season/a.mkv", "Season/b.mkv", "Season/absent.mkv", "extra.webm"];
  current.torrent.files = files.map((fileName) => ({ ...video, fileName }));
  current.mediaCandidates = files.slice(0, 3);
  current.transferableFiles = files.slice(0, 2);
  vi.spyOn(magnetAPI, "getTask").mockResolvedValue(current);
  const transfer = vi.spyOn(magnetAPI, "transferFiles")
    .mockResolvedValueOnce({succeeded: [files[0]], failed: [{fileName: files[1], message: "文件缺失"}], skipped: []})
    .mockResolvedValue({succeeded: [files[1]], failed: [], skipped: []});
  render(<MagnetDetailDialog open taskID="A" onOpenChange={() => {}} />);
  expect((await screen.findByTitle("此格式不能作为主视频入库")).hasAttribute("disabled")).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "转移全部" }));
  expect(screen.getByText(/全部视频 · 将转移 2 个视频/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fireEvent.click(screen.getByRole("button", { name: "转移此目录" }));
  expect(screen.getByText(/Season · 将转移 2 个视频/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "确认转移" }));
  await waitFor(() => expect(transfer).toHaveBeenCalledWith("A", files.slice(0, 2)));
  fireEvent.click(await screen.findByRole("button", { name: "重试失败文件" }));
  expect(screen.getByText(/重试失败文件 · 将转移 1 个视频/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "确认转移" }));
  await waitFor(() => expect(transfer).toHaveBeenLastCalledWith("A", [files[1]]));
});

it("转移后后台刷新详情失败时保留弹窗与失败重试入口", async () => {
  const current = task("A");
  const onOpenChange = vi.fn();
  vi.spyOn(magnetAPI, "getTask")
    .mockResolvedValueOnce(current)
    .mockRejectedValueOnce(new Error("刷新失败"));
  vi.spyOn(magnetAPI, "transferFiles").mockResolvedValue({
    succeeded: [],
    skipped: [],
    failed: [{ fileName: "A.mkv", message: "文件缺失" }],
  });
  render(<><Toaster /><MagnetDetailDialog open taskID="A" onOpenChange={onOpenChange} /></>);
  fireEvent.click(await screen.findByRole("button", { name: "转移此文件" }));
  fireEvent.click(screen.getByRole("button", { name: "确认转移" }));
  expect(await screen.findByRole("button", { name: "重试失败文件" })).toBeTruthy();
  expect(screen.getByText(/文件缺失/)).toBeTruthy();
  expect(onOpenChange).not.toHaveBeenCalled();
});

it("存在未保存的字幕组草稿时，只写字幕成功刷新不覆盖用户草稿", async () => {
  const current = task("A");
  vi.spyOn(magnetAPI, "getTask").mockResolvedValue(current);
  vi.spyOn(magnetAPI, "previewAddSubtitles").mockResolvedValue({
    subtitleFiles: {
      "ep01.ass": {
        subtitleFile: "ep01.ass",
        newFileName: "A.ass",
        targetPath: "/downloads/A.ass",
        targetRelPath: "A.ass",
        mediaFileName: "A.mkv",
        mediaFilePath: "A.mkv",
      },
    },
  });
  vi.spyOn(magnetAPI, "uploadSubtitles").mockResolvedValue({
    successCount: 1,
    succeededSources: ["ep01.ass"],
    failedDetails: {},
  });

  render(<><Toaster /><MagnetDetailDialog open taskID="A" onOpenChange={() => {}} /></>);
  await screen.findByText("A.mkv");

  // 修改字幕组产生未保存草稿
  const groupInput = screen.getByPlaceholderText(/字幕组/i) as HTMLInputElement;
  fireEvent.change(groupInput, { target: { value: "MyDraftGroup" } });
  expect(groupInput.value).toBe("MyDraftGroup");

  // 打开字幕转移助手完成只写字幕（因未保存草稿，同步媒体库自动置灰）
  fireEvent.click(screen.getByRole("button", { name: /转移字幕/ }));
  const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
  fireEvent.change(fileInput, { target: { files: [new File(["hello"], "ep01.ass")] } });
  fireEvent.click(screen.getByRole("button", { name: /生成预览/ }));
  await screen.findByText("转移预览与确认");
  fireEvent.click(screen.getByRole("button", { name: /确认转移/ }));

  await waitFor(() => expect(screen.queryByText("转移预览与确认")).toBeNull());
  // 草稿内容必须保持不被后台刷新覆盖
  expect(groupInput.value).toBe("MyDraftGroup");
});

it("已转移任务补选字体包时提示补下载，取消后恢复普通更新", async () => {
  const current = task("A");
  current.downloadStatus = "transferred";
  current.torrent.files.push({ ...current.torrent.files[0], fileName: "Fonts.7z", media: false, download: false });
  vi.spyOn(magnetAPI, "getTask").mockResolvedValue({ ...current, completedFiles: ["A.mkv"] });
  render(<MagnetDetailDialog open taskID="A" onOpenChange={() => {}} />);
  fireEvent.click(await screen.findByTitle("点击加入下载"));
  expect(screen.getByRole("button", { name: "更新并补下载" })).toBeTruthy();
  fireEvent.click(screen.getAllByTitle("点击取消下载")[1]);
  expect(screen.getByRole("button", { name: "更新" })).toBeTruthy();
});
