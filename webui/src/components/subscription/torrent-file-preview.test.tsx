import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { EpisodePreview } from "@/api/subscription";
import { EpisodePreviewBadge } from "./torrent-file-preview";

function renderBadge(preview: EpisodePreview) {
  const html = renderToStaticMarkup(<EpisodePreviewBadge preview={preview} />);
  return { html, text: html.replace(/<[^>]+>/g, "") };
}

describe("文件集数预览", () => {
  it("单集默认只显示季集号", () => {
    expect(renderBadge({ season: 1, episode: 9 }).text).toBe("S01E09");
  });

  it("偏移变化时从入库集数指向当前预览，并提供读屏说明", () => {
    const { html, text } = renderBadge({
      season: 1, episode: 15, transferredEpisode: { season: 1, episode: 1 },
    });
    expect(text).toBe("S01E01→S01E15");
    expect(html).toContain('aria-label="已入库 S01E01，当前预览 S01E15"');
  });

  it("入库和预览一致时只显示一次，并保留第零集", () => {
    const episode = { season: 1, episode: 0 };
    expect(renderBadge({ ...episode, transferredEpisode: episode }).text).toBe("S01E00");
  });

  it("无法识别预览时保留已知的入库集数", () => {
    const { html, text } = renderBadge({ transferredEpisode: { season: 2, episode: 12 } });
    expect(text).toBe("S02E12");
    expect(html).toContain('aria-label="已入库 S02E12，当前集数未识别"');
  });

  it("没有可用集数时不渲染标签", () => {
    expect(renderBadge({}).html).toBe("");
  });

  it("合集优先显示合集标签", () => {
    const html = renderToStaticMarkup(
      <EpisodePreviewBadge preview={{ season: 1, episode: 1 }} collection />
    );
    expect(html.replace(/<[^>]+>/g, "")).toBe("合集");
  });
});
