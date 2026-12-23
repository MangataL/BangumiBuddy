import { describe, expect, it } from "vitest";

import type { BangumiCandidate } from "@/api/discovery";

import {
  filterScheduleBangumis,
  getCurrentSeason,
  groupBangumisByWeekday,
  isMovieBangumi,
  matchSeasonBangumis,
  weekdayOptions,
} from "./discovery-options";

function candidate(
  id: string,
  weekday: number,
  releaseGroupsKnownEmpty = false
): BangumiCandidate {
  return {
    bangumiID: id,
    name: `番剧 ${id}`,
    posterURL: "",
    weekday,
    airStartDate: "",
    releaseGroupsKnownEmpty,
  };
}

describe("discovery view model", () => {
  it("按月份确定季度", () => {
    expect(getCurrentSeason(new Date("2026-01-15T12:00:00Z"))).toBe("winter");
    expect(getCurrentSeason(new Date("2026-04-15T12:00:00Z"))).toBe("spring");
    expect(getCurrentSeason(new Date("2026-07-15T12:00:00Z"))).toBe("summer");
    expect(getCurrentSeason(new Date("2026-10-15T12:00:00Z"))).toBe("fall");
  });

  it("按放送日分组并把剧场版保留为独立入口", () => {
    const groups = groupBangumisByWeekday([
      candidate("1", 5),
      candidate("2", 5),
      candidate("3", 0),
      candidate("movie", 7),
      candidate("other", 8),
    ]);

    expect(groups[5].map((item) => item.bangumiID)).toEqual(["1", "2"]);
    expect(groups[0].map((item) => item.bangumiID)).toEqual(["3"]);
    expect(groups[7].map((item) => item.bangumiID)).toEqual(["movie"]);
    expect(groups[8].map((item) => item.bangumiID)).toEqual(["other"]);
    expect(weekdayOptions.some((item) => item.value === 7)).toBe(false);
  });

  it("把星期值 7 识别为剧场版", () => {
    expect(isMovieBangumi(candidate("movie", 7))).toBe(true);
    expect(isMovieBangumi(candidate("tv", 0))).toBe(false);
  });

  it("按可订阅和已订阅状态筛选", () => {
    const items = [
      candidate("none", 1, true),
      candidate("available", 1),
      { ...candidate("subscribed", 1), subscribedGroupCount: 1 },
    ];

    expect(
      filterScheduleBangumis(items, "available").map((item) => item.bangumiID)
    ).toEqual(["available", "subscribed"]);
    expect(
      filterScheduleBangumis(items, "subscribed").map((item) => item.bangumiID)
    ).toEqual(["subscribed"]);
  });

  it("在当前季度中忽略大小写、全角和空格匹配番名", () => {
    const items = [{ ...candidate("fx", 4), name: "ＦＸ战士 久留美" }];
    expect(matchSeasonBangumis(items, "fx 战士")).toEqual(items);
    expect(matchSeasonBangumis(items, " ")).toEqual([]);
  });
});
