export const DEFAULT_SCHEDULED_WASH_CRON = "0 4 * * *";

export interface CronFieldMeta {
  key: "minute" | "hour" | "dom" | "month" | "dow";
  label: string;
  rangeLabel: string;
  min: number;
  max: number;
  aliases?: Record<string, number>;
}

export const CRON_FIELDS: readonly CronFieldMeta[] = [
  { key: "minute", label: "分钟", rangeLabel: "0-59", min: 0, max: 59 },
  { key: "hour", label: "小时", rangeLabel: "0-23", min: 0, max: 23 },
  { key: "dom", label: "日期", rangeLabel: "1-31", min: 1, max: 31 },
  {
    key: "month",
    label: "月份",
    rangeLabel: "1-12",
    min: 1,
    max: 12,
    aliases: {
      jan: 1,
      feb: 2,
      mar: 3,
      apr: 4,
      may: 5,
      jun: 6,
      jul: 7,
      aug: 8,
      sep: 9,
      oct: 10,
      nov: 11,
      dec: 12,
    },
  },
  {
    key: "dow",
    label: "星期",
    rangeLabel: "0-6 (0/7=周日)",
    min: 0,
    max: 7,
    aliases: {
      sun: 0,
      mon: 1,
      tue: 2,
      wed: 3,
      thu: 4,
      fri: 5,
      sat: 6,
    },
  },
] as const;

export interface CronPreset {
  label: string;
  expression: string;
}

export const CRON_PRESETS: readonly CronPreset[] = [
  { label: "每天 04:00", expression: "0 4 * * *" },
  { label: "每天 02:00", expression: "0 2 * * *" },
  { label: "每周日 04:00", expression: "0 4 * * 0" },
  { label: "每周一 04:00", expression: "0 4 * * 1" },
  { label: "每 6 小时", expression: "0 */6 * * *" },
  { label: "每月 1 日 04:00", expression: "0 4 1 * *" },
] as const;

export interface ParsedCron {
  minute: Set<number>;
  hour: Set<number>;
  dom: Set<number>;
  domWildcard: boolean;
  month: Set<number>;
  dow: Set<number>;
  dowWildcard: boolean;
  rawFields: [string, string, string, string, string];
}

export type CronParseResult =
  | { valid: true; parsed: ParsedCron }
  | { valid: false; error: string };

const WEEKDAY_NAMES = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

function parseCronAtom(token: string, meta: CronFieldMeta): number | null {
  const lower = token.toLowerCase();
  if (meta.aliases && lower in meta.aliases) {
    return meta.aliases[lower];
  }
  if (!/^\d+$/.test(token)) {
    return null;
  }
  const num = Number(token);
  if (num < meta.min || num > meta.max) {
    return null;
  }
  return num;
}

function parseCronField(
  raw: string,
  meta: CronFieldMeta
): { values: Set<number> } | { error: string } {
  const values = new Set<number>();
  const parts = raw.split(",");

  for (const part of parts) {
    if (!part) {
      return { error: `${meta.label}字段存在空项` };
    }
    const slashParts = part.split("/");
    if (slashParts.length > 2) {
      return { error: `${meta.label}字段格式无效：${part}` };
    }

    const [rangeExpr, stepExpr] = slashParts;
    let step = 1;
    if (stepExpr !== undefined) {
      if (!/^\d+$/.test(stepExpr)) {
        return { error: `${meta.label}步长必须为正整数：${part}` };
      }
      step = Number(stepExpr);
      if (step <= 0) {
        return { error: `${meta.label}步长必须大于 0：${part}` };
      }
    }

    let start: number;
    let end: number;
    if (rangeExpr === "*" || rangeExpr === "?") {
      if (rangeExpr === "?" && meta.key !== "dom" && meta.key !== "dow") {
        return { error: `${meta.label}字段不支持 ?` };
      }
      start = meta.min;
      end = meta.key === "dow" ? 6 : meta.max;
    } else if (rangeExpr.includes("-")) {
      const bounds = rangeExpr.split("-");
      if (bounds.length !== 2 || !bounds[0] || !bounds[1]) {
        return { error: `${meta.label}范围格式无效：${part}` };
      }
      const s = parseCronAtom(bounds[0], meta);
      const e = parseCronAtom(bounds[1], meta);
      if (s === null || e === null || s > e) {
        return {
          error: `${meta.label}范围超出 ${meta.rangeLabel} 或起点大于终点：${part}`,
        };
      }
      start = s;
      end = e;
    } else {
      const single = parseCronAtom(rangeExpr, meta);
      if (single === null) {
        return {
          error: `${meta.label}值超出 ${meta.rangeLabel}：${part}`,
        };
      }
      start = single;
      end = stepExpr !== undefined ? (meta.key === "dow" ? 6 : meta.max) : single;
    }

    for (let v = start; v <= end; v += step) {
      values.add(meta.key === "dow" && v === 7 ? 0 : v);
    }
  }

  if (values.size === 0) {
    return { error: `${meta.label}字段未匹配任何有效值` };
  }
  return { values };
}

export function parseCronExpression(expr: string): CronParseResult {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { valid: false, error: "Cron 表达式不能为空" };
  }
  const fields = trimmed.split(/\s+/);
  if (fields.length !== 5) {
    return {
      valid: false,
      error: "Cron 表达式必须为标准 5 段格式（分 时 日 月 周，如 0 4 * * *）",
    };
  }

  const sets: Set<number>[] = [];
  for (let i = 0; i < 5; i++) {
    const res = parseCronField(fields[i], CRON_FIELDS[i]);
    if ("error" in res) {
      return { valid: false, error: res.error };
    }
    sets.push(res.values);
  }

  return {
    valid: true,
    parsed: {
      minute: sets[0],
      hour: sets[1],
      dom: sets[2],
      domWildcard: fields[2] === "*" || fields[2] === "?",
      month: sets[3],
      dow: sets[4],
      dowWildcard: fields[4] === "*" || fields[4] === "?",
      rawFields: [fields[0], fields[1], fields[2], fields[3], fields[4]],
    },
  };
}

export function validateScheduledWashCron(
  value: string,
  enabled: boolean
): string {
  const trimmed = value.trim();
  if (!trimmed) {
    return enabled
      ? "请填写定时执行 Cron 表达式（如 0 4 * * * 表示每天 04:00）"
      : "";
  }
  const parsed = parseCronExpression(trimmed);
  if (!parsed.valid) {
    return parsed.error;
  }
  return "";
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function formatClock(hourRaw: string, minuteRaw: string): string | null {
  if (!/^\d+$/.test(hourRaw) || !/^\d+$/.test(minuteRaw)) {
    return null;
  }
  return `${pad2(Number(hourRaw))}:${pad2(Number(minuteRaw))}`;
}

function formatDowLabel(dowRaw: string): string | null {
  const singleMatch = /^([0-7])$/.exec(dowRaw);
  if (singleMatch) {
    return WEEKDAY_NAMES[Number(singleMatch[1]) % 7];
  }
  const rangeMatch = /^([0-7])-([0-7])$/.exec(dowRaw);
  if (rangeMatch) {
    const a = Number(rangeMatch[1]) % 7;
    const b = Number(rangeMatch[2]) % 7;
    return `${WEEKDAY_NAMES[a]}至${WEEKDAY_NAMES[b]}`;
  }
  return null;
}

export function describeCronExpression(expr: string): string {
  const res = parseCronExpression(expr);
  if (!res.valid) {
    return "";
  }
  const [min, hour, dom, month, dow] = res.parsed.rawFields;
  const clock = formatClock(hour, min);

  if (month === "*" && dom === "*" && dow === "*") {
    if (clock) return `每天 ${clock} 执行`;
    const everyMin = /^\*\/(\d+)$/.exec(min);
    if (everyMin && hour === "*") return `每 ${everyMin[1]} 分钟执行`;
    const everyHour = /^\*\/(\d+)$/.exec(hour);
    if (everyHour && min === "0") return `每 ${everyHour[1]} 小时整点执行`;
    if (everyHour && /^\d+$/.test(min)) {
      return `每 ${everyHour[1]} 小时的第 ${min} 分执行`;
    }
  }

  if (month === "*" && dom === "*" && dow !== "*" && clock) {
    const dowText = formatDowLabel(dow);
    if (dowText) return `每${dowText} ${clock} 执行`;
  }

  if (month === "*" && dom !== "*" && dow === "*" && clock && /^\d+$/.test(dom)) {
    return `每月 ${dom} 日 ${clock} 执行`;
  }

  return `自定义计划（分 ${min} / 时 ${hour} / 日 ${dom} / 月 ${month} / 周 ${dow}）`;
}

function matchesDay(date: Date, parsed: ParsedCron): boolean {
  const domMatch = parsed.dom.has(date.getDate());
  const dowMatch = parsed.dow.has(date.getDay());
  if (parsed.domWildcard && parsed.dowWildcard) return true;
  if (parsed.domWildcard) return dowMatch;
  if (parsed.dowWildcard) return domMatch;
  return domMatch || dowMatch;
}

export function getNextCronRuns(
  expr: string,
  count = 3,
  from: Date = new Date()
): Date[] {
  const res = parseCronExpression(expr);
  if (!res.valid || count <= 0) {
    return [];
  }
  const { parsed } = res;
  const runs: Date[] = [];

  const cursor = new Date(from.getTime());
  cursor.setSeconds(0, 0);
  cursor.setMinutes(cursor.getMinutes() + 1);

  const maxYear = from.getFullYear() + 5;
  while (runs.length < count && cursor.getFullYear() <= maxYear) {
    if (!parsed.month.has(cursor.getMonth() + 1)) {
      cursor.setMonth(cursor.getMonth() + 1, 1);
      cursor.setHours(0, 0, 0, 0);
      continue;
    }
    if (!matchesDay(cursor, parsed)) {
      cursor.setDate(cursor.getDate() + 1);
      cursor.setHours(0, 0, 0, 0);
      continue;
    }
    if (!parsed.hour.has(cursor.getHours())) {
      cursor.setHours(cursor.getHours() + 1, 0, 0, 0);
      continue;
    }
    if (!parsed.minute.has(cursor.getMinutes())) {
      cursor.setMinutes(cursor.getMinutes() + 1, 0, 0);
      continue;
    }
    runs.push(new Date(cursor.getTime()));
    cursor.setMinutes(cursor.getMinutes() + 1, 0, 0);
  }
  return runs;
}

export function formatCronRunTime(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}
