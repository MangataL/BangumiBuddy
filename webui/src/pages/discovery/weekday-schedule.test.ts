import { describe, expect, it } from "vitest";

import { weekdayOptions as weekdays } from "./discovery-options";
import { getAdjacentWeekdayValue, getCurrentWeekday } from "./weekday-schedule";

describe("weekday schedule helpers", () => {
  it("会用真实日期换算当前星期", () => {
    expect(getCurrentWeekday(new Date(2026, 6, 8, 12))).toBe(3);
  });

  it("每周按周一到周日固定排布，星期日对应 0", () => {
    expect(weekdays.map(({ value }) => value)).toEqual([1, 2, 3, 4, 5, 6, 0]);
  });

  it("上一列和下一列会按当前排序循环", () => {
    expect(getAdjacentWeekdayValue(weekdays, 3, 1)).toBe(4);
    expect(getAdjacentWeekdayValue(weekdays, 3, -1)).toBe(2);
    expect(getAdjacentWeekdayValue(weekdays, 0, 1)).toBe(1);
    expect(getAdjacentWeekdayValue(weekdays, 1, -1)).toBe(0);
  });
});
