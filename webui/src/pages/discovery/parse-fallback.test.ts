import { describe, expect, it } from "vitest";

import {
  extractBangumiNameFromParseError,
  isTMDBMatchFailure,
  resolveDiscoveryBangumiName,
} from "./parse-fallback";

describe("extractBangumiNameFromParseError", () => {
  it("extracts bangumi name from TMDB not-found message", () => {
    expect(
      extractBangumiNameFromParseError(
        "未搜索到番剧，番剧名称: Clevatess II-魔兽之王与虚假的勇者传承-"
      )
    ).toBe("Clevatess II-魔兽之王与虚假的勇者传承-");
  });

  it("returns empty string when message has no bangumi name", () => {
    expect(extractBangumiNameFromParseError("网络错误")).toBe("");
  });
});

describe("isTMDBMatchFailure", () => {
  it("detects TMDB search miss errors", () => {
    expect(
      isTMDBMatchFailure(
        "未搜索到番剧，番剧名称: Clevatess II-魔兽之王与虚假的勇者传承-"
      )
    ).toBe(true);
    expect(isTMDBMatchFailure("网络错误")).toBe(false);
  });
});

describe("resolveDiscoveryBangumiName", () => {
  const message = "未搜索到番剧，番剧名称: 错误名";

  it("按详情、选中条目、错误信息的顺序预填番名", () => {
    expect(resolveDiscoveryBangumiName("详情名", "季度名", message)).toBe(
      "详情名"
    );
    expect(resolveDiscoveryBangumiName(undefined, "搜索名", message)).toBe(
      "搜索名"
    );
  });

  it("来源没有返回番名时保留 RSS 解析出的名称", () => {
    expect(resolveDiscoveryBangumiName("", "", message)).toBe("错误名");
  });
});
