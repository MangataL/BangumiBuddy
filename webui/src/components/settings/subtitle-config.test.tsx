// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { configAPI, type SubtitleOperatorConfig } from "@/api/config";
import { TouchProvider } from "@/components/common/touch-provider";
import { SubtitleConfig } from "./subtitle-config";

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
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const defaultConfig: SubtitleOperatorConfig = {
  useOTF: false,
  useSimilarFont: false,
  useSystemFontsDir: false,
  coverExistSubFont: false,
  generateNewFile: false,
  checkGlyphs: false,
};

describe("SubtitleConfig 字体管理", () => {
  it("已初始化后支持增量同步与强制全量重建", async () => {
    const getStats = vi
      .spyOn(configAPI, "getSubtitleFontMetaSetStats")
      .mockResolvedValue({ total: 10, initDone: true, needsRebuild: false });
    const syncSpy = vi
      .spyOn(configAPI, "initSubtitleFontMetaSet")
      .mockResolvedValue({
        added: 2,
        updated: 1,
        removed: 0,
        unchanged: 7,
        failed: 0,
        total: 12,
      });
    const onStatsUpdate = vi.fn();

    render(
      <TouchProvider>
        <SubtitleConfig
          subtitleConfig={defaultConfig}
          setSubtitleConfig={vi.fn()}
          loading={false}
          onFontStatsUpdate={onStatsUpdate}
        />
      </TouchProvider>
    );

    await waitFor(() => expect(getStats).toHaveBeenCalledTimes(1));

    const syncBtn = await screen.findByTitle("增量同步字体库");
    fireEvent.click(syncBtn);
    await waitFor(() => expect(syncSpy).toHaveBeenCalledWith(false));

    const rebuildBtn = await screen.findByTitle("强制全量重建字体索引");
    fireEvent.click(rebuildBtn);
    await waitFor(() => expect(syncSpy).toHaveBeenCalledWith(true));
    expect(onStatsUpdate).toHaveBeenCalledTimes(2);
  });

  it("支持打开上传弹窗并上传字体文件入库", async () => {
    vi.spyOn(configAPI, "getSubtitleFontMetaSetStats").mockResolvedValue({
      total: 1,
      initDone: true,
      needsRebuild: false,
    });
    const uploadSpy = vi.spyOn(configAPI, "uploadFonts").mockResolvedValue({
      importedFiles: 1,
      addedFaces: 2,
      skippedFiles: 0,
      total: 3,
    });
    const onStatsUpdate = vi.fn();

    render(
      <TouchProvider>
        <SubtitleConfig
          subtitleConfig={defaultConfig}
          setSubtitleConfig={vi.fn()}
          loading={false}
          onFontStatsUpdate={onStatsUpdate}
        />
      </TouchProvider>
    );

    const openUploadBtn = await screen.findByTitle("上传字体");
    fireEvent.click(openUploadBtn);

    const fileInput = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement;
    expect(fileInput).toBeTruthy();

    const fakeFont = new File(["font-bytes"], "custom.ttf", {
      type: "font/ttf",
    });
    fireEvent.change(fileInput, { target: { files: [fakeFont] } });

    expect(await screen.findByText("custom.ttf")).toBeTruthy();

    const submitBtn = screen.getByRole("button", { name: /开始上传（1）/ });
    fireEvent.click(submitBtn);

    await waitFor(() => expect(uploadSpy).toHaveBeenCalledWith([fakeFont]));
    expect(
      await screen.findByText(/入库 1 个文件（新增 2 条索引），跳过 0 个已收录文件/)
    ).toBeTruthy();
    expect(onStatsUpdate).toHaveBeenCalledTimes(1);
  });
});
