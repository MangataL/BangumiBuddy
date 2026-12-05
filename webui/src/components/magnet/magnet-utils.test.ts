import { expect, it } from "vitest";
import type { TorrentFile } from "@/api/magnet";
import { hasFileEdits } from "./magnet-utils";

it("撤回文件选择和集数修改后允许转移", () => {
  const original: TorrentFile = {
    fileName: "剧集.mkv",
    season: 1,
    episode: 2,
    media: true,
    download: true,
    linkFile: "",
  };
  const saved = [original];
  const edited = { ...original, download: false, episode: 3 };
  expect(hasFileEdits([edited], saved)).toBe(true);
  expect(hasFileEdits([{ ...edited, download: true }], saved)).toBe(true);
  expect(hasFileEdits([{ ...edited, download: true, episode: 2 }], saved)).toBe(false);
});
