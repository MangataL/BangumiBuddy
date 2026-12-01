import { describe, expect, it } from "vitest";
import {
  describeCronExpression,
  formatCronRunTime,
  getNextCronRuns,
  parseCronExpression,
} from "./cron";

describe("cron utils", () => {
  it("parses valid standard 5-field expressions and rejects invalid ones", () => {
    expect(parseCronExpression("0 4 * * *").valid).toBe(true);
    expect(parseCronExpression("*/15 * * * *").valid).toBe(true);
    expect(parseCronExpression("0 3 * * 1-5").valid).toBe(true);
    expect(parseCronExpression("0 4 1,15 * 7").valid).toBe(true);
    expect(parseCronExpression("0 4 * jan mon").valid).toBe(true);

    expect(parseCronExpression("").valid).toBe(false);
    expect(parseCronExpression("0 4 * *").valid).toBe(false);
    expect(parseCronExpression("0 0 4 * * *").valid).toBe(false);
    expect(parseCronExpression("60 4 * * *").valid).toBe(false);
    expect(parseCronExpression("0 24 * * *").valid).toBe(false);
    expect(parseCronExpression("0 4 0 * *").valid).toBe(false);
    expect(parseCronExpression("0 4 * 13 *").valid).toBe(false);
    expect(parseCronExpression("0 4 * * 8").valid).toBe(false);
    expect(parseCronExpression("*/0 * * * *").valid).toBe(false);
    expect(parseCronExpression("5-2 * * * *").valid).toBe(false);
  });

  it("produces human-readable Chinese descriptions", () => {
    expect(describeCronExpression("0 4 * * *")).toBe("每天 04:00 执行");
    expect(describeCronExpression("30 5 * * 0")).toBe("每周日 05:30 执行");
    expect(describeCronExpression("0 3 * * 1-5")).toBe("每周一至周五 03:00 执行");
    expect(describeCronExpression("0 4 1 * *")).toBe("每月 1 日 04:00 执行");
    expect(describeCronExpression("0 */6 * * *")).toBe("每 6 小时整点执行");
    expect(describeCronExpression("*/30 * * * *")).toBe("每 30 分钟执行");
    expect(describeCronExpression("invalid")).toBe("");
  });

  it("computes next execution times accurately", () => {
    const base = new Date(2026, 4, 10, 3, 30, 0); // 2026-05-10 03:30 (Sun)
    const daily = getNextCronRuns("0 4 * * *", 3, base).map(formatCronRunTime);
    expect(daily).toEqual([
      "2026-05-10 04:00",
      "2026-05-11 04:00",
      "2026-05-12 04:00",
    ]);

    const weeklySun = getNextCronRuns("30 5 * * 7", 2, base).map(
      formatCronRunTime
    );
    expect(weeklySun).toEqual(["2026-05-10 05:30", "2026-05-17 05:30"]);

    expect(getNextCronRuns("0 4 31 2 *", 3, base)).toEqual([]);
  });
});
