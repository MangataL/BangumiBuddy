import { useState } from "react";
import type { MagnetTransferResult } from "@/api/magnet";
import { Button } from "@/components/ui/button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { useToast } from "@/hooks/useToast";
import { extractErrorMessage } from "@/utils/error";

export interface TransferSelection {
  title: string;
  fileNames: string[];
}

interface FileTransferDialogProps {
  selection: TransferSelection | null;
  onSelectionChange: (selection: TransferSelection | null) => void;
  transferableNames: ReadonlySet<string>;
  disabled: boolean;
  onTransfer: (fileNames: string[]) => Promise<MagnetTransferResult>;
}

export function FileTransferDialog({
  selection,
  onSelectionChange,
  transferableNames,
  disabled,
  onTransfer,
}: FileTransferDialogProps) {
  const { toast } = useToast();
  const fileNames =
    selection?.fileNames.filter((name) => transferableNames.has(name)) ?? [];
  const [failures, setFailures] = useState<MagnetTransferResult["failed"]>([]);
  const runTransfer = async () => {
    onSelectionChange(null);
    try {
      const response = await onTransfer(fileNames);
      setFailures(response.failed);
      if (response.warning) {
        toast({ title: "转移警告", description: response.warning });
      }
    } catch (error) {
      toast({
        title: "转移失败",
        description: extractErrorMessage(error),
        variant: "destructive",
      });
    }
  };
  const retryNames = failures
    .map((file) => file.fileName)
    .filter((name) => transferableNames.has(name));
  return (
    <>
      {failures.length > 0 && (
        <div
          role="status"
          className="space-y-2 rounded-lg border bg-muted/30 px-3 py-2 text-sm"
        >
          <p>{failures.length} 个文件转移失败</p>
          <ul className="max-h-36 overflow-auto text-xs text-destructive">
            {failures.map(({ fileName, message }) => (
              <li key={fileName} className="break-all">
                {fileName}：{message}
              </li>
            ))}
          </ul>
          <Button
            size="sm"
            variant="outline"
            disabled={disabled || retryNames.length === 0}
            onClick={() =>
              onSelectionChange({
                title: "重试失败文件",
                fileNames: retryNames,
              })
            }
          >
            重试失败文件
          </Button>
        </div>
      )}
      <AlertDialog
        open={!!selection}
        onOpenChange={(open) => {
          if (!open) onSelectionChange(null);
        }}
      >
        <AlertDialogContent className="w-[92vw] rounded-xl">
          <AlertDialogHeader>
            <AlertDialogTitle>确认转移</AlertDialogTitle>
            <AlertDialogDescription className="break-all">
              {selection?.title} · 将转移 {fileNames.length}{" "}
              个视频，已入库的视频会重新转移。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={disabled || fileNames.length === 0}
              onClick={runTransfer}
            >
              确认转移
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
