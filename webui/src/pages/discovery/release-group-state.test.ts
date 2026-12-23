import { describe, expect, it } from "vitest";

import type { ReleaseGroupCandidate } from "@/api/discovery";
import { orderReleaseGroups } from "./release-group-state";

function createGroup(id: string, subscribed = false): ReleaseGroupCandidate {
  return {
    groupID: id,
    name: `字幕组 ${id}`,
    subscribed,
  };
}

describe("release group state", () => {
  it("已订阅字幕组置顶且各分组保持原顺序", () => {
    const groups = [
      createGroup("a"),
      createGroup("subscribed-a", true),
      createGroup("b"),
      createGroup("subscribed-b", true),
    ];

    expect(orderReleaseGroups(groups).map((item) => item.groupID)).toEqual([
      "subscribed-a",
      "subscribed-b",
      "a",
      "b",
    ]);
    expect(groups.map((item) => item.groupID)).toEqual([
      "a",
      "subscribed-a",
      "b",
      "subscribed-b",
    ]);
  });
});
