import { useRef, useState } from "react";
import { Upload, X, FileText, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { cn } from "@/lib/utils";
import { useToast } from "@/hooks/useToast";

export const SUPPORTED_SUBTITLE_EXTENSIONS = [
  ".srt",
  ".ass",
  ".ssa",
  ".sub",
  ".idx",
  ".vtt",
] as const;

export const MAX_SUBTITLE_FILE_SIZE = 10 * 1024 * 1024; // 10MB
export const MAX_SUBTITLE_TOTAL_SIZE = 50 * 1024 * 1024; // 50MB

export function isSupportedSubtitleFileName(name: string): boolean {
  const lower = name.toLowerCase();
  return SUPPORTED_SUBTITLE_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

export interface MergeSubtitleFilesResult {
  files: File[];
  ignoredCount: number;
  emptyFiles: string[];
  oversizedFiles: string[];
  replacedNames: string[];
  totalExceeded: boolean;
}

export function mergeSubtitleFiles(
  existing: File[],
  incoming: File[]
): MergeSubtitleFilesResult {
  const next = [...existing];
  let totalSize = existing.reduce((sum, f) => sum + f.size, 0);
  let ignoredCount = 0;
  const emptyFiles: string[] = [];
  const oversizedFiles: string[] = [];
  const replacedNames: string[] = [];
  let totalExceeded = false;

  for (const file of incoming) {
    if (!isSupportedSubtitleFileName(file.name)) {
      ignoredCount++;
      continue;
    }
    if (file.size === 0) {
      emptyFiles.push(file.name);
      continue;
    }
    if (file.size > MAX_SUBTITLE_FILE_SIZE) {
      oversizedFiles.push(file.name);
      continue;
    }

    const existingIndex = next.findIndex((f) => f.name === file.name);
    const delta =
      existingIndex >= 0 ? file.size - next[existingIndex].size : file.size;

    if (totalSize + delta > MAX_SUBTITLE_TOTAL_SIZE) {
      totalExceeded = true;
      continue;
    }

    if (existingIndex >= 0) {
      next[existingIndex] = file;
      replacedNames.push(file.name);
    } else {
      next.push(file);
    }
    totalSize += delta;
  }

  return {
    files: next,
    ignoredCount,
    emptyFiles,
    oversizedFiles,
    replacedNames,
    totalExceeded,
  };
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

interface LocalSubtitleUploaderProps {
  files: File[];
  onChange: (files: File[]) => void;
  className?: string;
}

export function LocalSubtitleUploader({
  files,
  onChange,
  className,
}: LocalSubtitleUploaderProps) {
  const { toast } = useToast();
  const inputRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);

  const totalSize = files.reduce((sum, f) => sum + f.size, 0);

  const handleIncomingFiles = (incomingList: FileList | File[] | null) => {
    if (!incomingList || incomingList.length === 0) return;
    const incoming = Array.from(incomingList);
    const result = mergeSubtitleFiles(files, incoming);
    onChange(result.files);

    if (result.ignoredCount > 0) {
      toast({
        title: "已忽略不支持的文件",
        description: `暂仅支持直接上传字幕文件（${SUPPORTED_SUBTITLE_EXTENSIONS.join(" / ")}），已忽略 ${result.ignoredCount} 个文件`,
      });
    }
    if (result.emptyFiles.length > 0) {
      toast({
        title: "已忽略空字幕文件",
        description: `文件内容为空，未加入列表：${result.emptyFiles.join("、")}`,
        variant: "destructive",
      });
    }
    if (result.oversizedFiles.length > 0) {
      toast({
        title: "文件超过单文件大小上限（10MB）",
        description: result.oversizedFiles.join("、"),
        variant: "destructive",
      });
    }
    if (result.totalExceeded) {
      toast({
        title: "总大小超过单次上传上限（50MB）",
        description: "超出上限的字幕未加入列表，请分批上传",
        variant: "destructive",
      });
    }
    if (result.replacedNames.length > 0) {
      toast({
        title: "已替换同名字幕",
        description: `已更新 ${result.replacedNames.length} 个同名文件`,
      });
    }
  };

  return (
    <div className={cn("flex flex-col min-h-0 gap-3", className)}>
      <input
        ref={inputRef}
        type="file"
        multiple
        accept={SUPPORTED_SUBTITLE_EXTENSIONS.join(",")}
        className="hidden"
        onChange={(e) => {
          handleIncomingFiles(e.target.files);
          e.target.value = "";
        }}
      />

      <div
        role="button"
        tabIndex={0}
        onClick={() => inputRef.current?.click()}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            inputRef.current?.click();
          }
        }}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={(e) => {
          e.preventDefault();
          setDragging(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          handleIncomingFiles(e.dataTransfer.files);
        }}
        className={cn(
          "flex flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed px-4 py-6 text-center cursor-pointer transition-colors select-none",
          dragging
            ? "border-primary bg-primary/10"
            : "border-muted-foreground/25 hover:border-primary/50 hover:bg-muted/30"
        )}
      >
        <div className="p-2.5 rounded-xl bg-primary/10 text-primary">
          <Upload className="w-5 h-5" />
        </div>
        <div className="space-y-1">
          <p className="text-sm font-medium">
            拖拽字幕文件到此处，或点击选择
          </p>
          <p className="text-xs text-muted-foreground">
            支持多选 {SUPPORTED_SUBTITLE_EXTENSIONS.join(" / ")}，单文件 ≤ 10MB，单次总计 ≤ 50MB
          </p>
        </div>
      </div>

      {files.length > 0 && (
        <div className="flex-1 min-h-0 flex flex-col border rounded-2xl bg-muted/10 overflow-hidden">
          <div className="flex items-center justify-between px-3 py-2 border-b bg-muted/20">
            <span className="text-xs font-medium text-muted-foreground">
              已选 {files.length} 个字幕（共 {formatFileSize(totalSize)}）
            </span>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => onChange([])}
              className="h-6 px-2 text-xs text-muted-foreground hover:text-destructive"
            >
              <Trash2 className="w-3 h-3 mr-1" />
              清空
            </Button>
          </div>
          <ScrollArea className="flex-1">
            <div className="p-2 space-y-1.5">
              {files.map((file) => (
                <div
                  key={file.name}
                  className="flex items-center justify-between gap-2 px-3 py-2 rounded-xl bg-background border text-xs"
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <FileText className="w-3.5 h-3.5 text-primary flex-shrink-0" />
                    <span className="truncate font-medium" title={file.name}>
                      {file.name}
                    </span>
                    <span className="text-[11px] text-muted-foreground flex-shrink-0">
                      {formatFileSize(file.size)}
                    </span>
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={`移除 ${file.name}`}
                    onClick={() =>
                      onChange(files.filter((f) => f.name !== file.name))
                    }
                    className="h-6 w-6 flex-shrink-0 text-muted-foreground hover:text-destructive"
                  >
                    <X className="w-3.5 h-3.5" />
                  </Button>
                </div>
              ))}
            </div>
          </ScrollArea>
        </div>
      )}
    </div>
  );
}
