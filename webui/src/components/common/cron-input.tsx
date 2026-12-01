import { useMemo } from "react";
import { CalendarClock, CheckCircle2, HelpCircle } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import {
  CRON_FIELDS,
  CRON_PRESETS,
  describeCronExpression,
  formatCronRunTime,
  getNextCronRuns,
  parseCronExpression,
} from "@/utils/cron";

export interface CronInputProps {
  id?: string;
  label?: string;
  value: string;
  error?: string;
  onChange: (value: string) => void;
}

export function CronInput({
  id = "cron-expression",
  label = "定时执行规则（Cron 表达式）",
  value,
  error,
  onChange,
}: CronInputProps) {
  const trimmed = value.trim();

  const fieldValues = useMemo(() => {
    const parts = trimmed ? trimmed.split(/\s+/) : [];
    return CRON_FIELDS.map((_, idx) => parts[idx] ?? "*");
  }, [trimmed]);

  const parsed = useMemo(() => parseCronExpression(value), [value]);
  const description = useMemo(
    () => (parsed.valid ? describeCronExpression(value) : ""),
    [parsed.valid, value]
  );
  const nextRuns = useMemo(
    () => (parsed.valid ? getNextCronRuns(value, 3) : []),
    [parsed.valid, value]
  );

  const handleFieldChange = (index: number, nextToken: string) => {
    const sanitized = nextToken.replace(/\s+/g, "");
    const nextFields = [...fieldValues];
    nextFields[index] = sanitized || "*";
    onChange(nextFields.join(" "));
  };

  return (
    <div className="space-y-3 rounded-xl border border-primary/10 bg-muted/20 p-3.5">
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Label htmlFor={id} className="text-sm font-medium">
            {label}
          </Label>
          {parsed.valid && !error && description && (
            <span className="inline-flex items-center gap-1 rounded-full bg-primary/10 px-2.5 py-0.5 text-xs font-medium text-primary">
              <CheckCircle2 className="h-3.5 w-3.5" />
              {description}
            </span>
          )}
        </div>

        <Input
          id={id}
          type="text"
          value={value}
          placeholder="0 4 * * *"
          onChange={(e) => onChange(e.target.value)}
          className={`rounded-xl font-mono ${
            error ? "border-destructive" : ""
          }`}
        />

        {error && (
          <span className="block text-sm text-destructive">{error}</span>
        )}
      </div>

      {/* 常用预设快捷选择 */}
      <div className="space-y-1.5">
        <div className="text-xs text-muted-foreground">常用预设（点击快速填入）</div>
        <div className="flex flex-wrap gap-1.5">
          {CRON_PRESETS.map((preset) => {
            const active = trimmed === preset.expression;
            return (
              <Button
                key={preset.expression}
                type="button"
                variant={active ? "default" : "outline"}
                size="sm"
                className="h-7 rounded-lg px-2.5 text-xs"
                onClick={() => onChange(preset.expression)}
              >
                {preset.label}
              </Button>
            );
          })}
        </div>
      </div>

      {/* 五段字段引导与双向编辑 */}
      <div className="space-y-1.5">
        <div className="flex items-center gap-1 text-xs text-muted-foreground">
          <HelpCircle className="h-3.5 w-3.5" />
          <span>
            标准 5 段格式：分 时 日 月 星期（支持 <code className="font-mono">*</code> 任意、
            <code className="font-mono">*/n</code> 每隔 n、
            <code className="font-mono">a-b</code> 范围、
            <code className="font-mono">a,b</code> 多值）
          </span>
        </div>
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
          {CRON_FIELDS.map((field, idx) => (
            <div
              key={field.key}
              className="rounded-lg border border-primary/10 bg-background/80 p-2 space-y-1"
            >
              <Label
                htmlFor={`${id}-${field.key}`}
                className="block text-xs font-medium"
              >
                {field.label}
              </Label>
              <Input
                id={`${id}-${field.key}`}
                aria-label={`Cron ${field.label}`}
                type="text"
                value={fieldValues[idx]}
                onChange={(e) => handleFieldChange(idx, e.target.value)}
                className="h-8 rounded-lg px-2 text-center font-mono text-xs"
              />
              <div className="text-[11px] text-muted-foreground text-center">
                {field.rangeLabel}
              </div>
            </div>
          ))}
        </div>
      </div>

      {/* 接下来 3 次执行时间预览 */}
      {parsed.valid && !error && nextRuns.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground pt-0.5">
          <CalendarClock className="h-3.5 w-3.5 shrink-0 text-primary" />
          <span>接下来 3 次执行：</span>
          {nextRuns.map((run) => (
            <code
              key={run.toISOString()}
              className="rounded bg-background px-1.5 py-0.5 font-mono text-[11px] text-foreground border border-primary/10"
            >
              {formatCronRunTime(run)}
            </code>
          ))}
        </div>
      )}
    </div>
  );
}
