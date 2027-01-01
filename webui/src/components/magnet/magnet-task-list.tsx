import { useState, useEffect, useLayoutEffect, useCallback, useRef } from "react";
import { useLocation } from "react-router-dom";
import { Trash2, ArrowUpFromLine, Loader2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import {
  Pagination,
  PaginationContent,
  PaginationEllipsis,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
} from "@/components/ui/pagination";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import { Checkbox } from "@/components/ui/checkbox";
import magnetAPI, { DownloadTaskSummary, ListTasksResp, TaskStatusSet } from "@/api/magnet";
import subscriptionAPI, { TorrentStatusSet } from "@/api/subscription";
import { useToast } from "@/hooks/useToast";
import { useVisibleInterval } from "@/hooks/useVisibleInterval";
import { useMobile } from "@/hooks/useMobile";
import { extractErrorMessage } from "@/utils/error";
import { MagnetDetailDialog } from "./magnet-detail-dialog";
import { renderTypeIcon, getTaskStatus, canTransfer } from "./magnet-utils";
import { formatFileSize } from "@/utils/util";

interface MagnetTaskListProps {
  refresh: boolean;
  onRefreshComplete?: () => void;
  pauseRefresh?: boolean;
  openTaskID?: string | null;
}

function taskPage(response: ListTasksResp, page: number, size: number) {
  const lastPage = Math.max(1, Math.ceil(response.total / size));
  return {
    page: Math.min(page, lastPage),
    size,
    tasks: Array.isArray(response.tasks) ? response.tasks : [],
  };
}

function pollingDelay(tasks: DownloadTaskSummary[]) {
  let delay = null;
  for (const task of tasks) {
    if (task.status !== TaskStatusSet.InitSuccess) continue;
    if (task.downloadStatus === TorrentStatusSet.Downloading) return 1000;
    if (task.downloadStatus === TorrentStatusSet.DownloadPaused) delay = 10000;
  }
  return delay;
}

export function MagnetTaskList({
  refresh,
  onRefreshComplete,
  pauseRefresh = false,
  openTaskID,
}: MagnetTaskListProps) {
  const location = useLocation();
  const { toast } = useToast();
  const isMobile = useMobile();
  const [result, setResult] = useState<ReturnType<typeof taskPage> | null>(null);
  const [loading, setLoading] = useState(false);
  const [currentPage, setCurrentPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [total, setTotal] = useState(0);
  const [finishedTransfers, setFinishedTransfers] = useState<string[]>([]);
  const tasks = result?.page === currentPage && result.size === pageSize ? result.tasks : [];
  const [deleteTaskInfo, setDeleteTaskInfo] = useState<{
    taskID: string;
    taskName: string;
    deleteFiles: boolean;
  } | null>(null);
  const [showDetailDialog, setShowDetailDialog] = useState(false);
  const [selectedTaskID, setSelectedTaskID] = useState<string | null>(null);
  const requestRef = useRef<AbortController | null>(null);

  const fetchTasks = useCallback(async (background = false) => {
    // 同一页只保留一个请求。手动刷新和翻页优先于后台轮询。
    if (background && requestRef.current) return;
    requestRef.current?.abort();
    const request = new AbortController();
    requestRef.current = request;
    try {
      if (!background) setLoading(true);
      const response = await magnetAPI.listTasks({
        page: currentPage,
        page_size: pageSize,
      }, request.signal);
      if (request.signal.aborted) return;
      setTotal(response.total);
      const result = taskPage(response, currentPage, pageSize);
      if (result.page !== currentPage) {
        setCurrentPage(result.page);
        return;
      }
      setResult(result);
    } catch (error) {
      if (request.signal.aborted) return;
      if (background) {
        console.error("刷新磁力任务失败", error);
      } else {
        toast({
          title: "获取磁力任务失败",
          description: extractErrorMessage(error),
          variant: "destructive",
        });
      }
    } finally {
      if (requestRef.current === request) {
        requestRef.current = null;
        if (!background) {
          setLoading(false);
          onRefreshComplete?.();
        }
      }
    }
  }, [currentPage, pageSize, toast, onRefreshComplete]);

  const activePage = useRef<typeof fetchTasks | null>(null);
  useLayoutEffect(() => {
    activePage.current = fetchTasks;
    return () => {
      activePage.current = null;
      requestRef.current?.abort();
      requestRef.current = null;
    };
  }, [fetchTasks]);

  // 删除会改变总数和后续页的内容，刷新时始终使用用户所在页的查询条件。
  const refreshAfterChange = useCallback(() => {
    void activePage.current?.();
  }, []);

  // 转移只影响对应任务。等正在翻到的页返回后按任务 ID 合并补读，不打断无关页。
  useEffect(() => {
    if (loading || !finishedTransfers.length) return;
    setFinishedTransfers([]);
    if (result?.page === currentPage && result.size === pageSize &&
        result.tasks.some(task => finishedTransfers.includes(task.taskID))) {
      void fetchTasks();
    }
  }, [loading, finishedTransfers, result, currentPage, pageSize, fetchTasks]);

  const pollTasks = useCallback(() => fetchTasks(true), [fetchTasks]);
  const polling = location.pathname.startsWith("/download") &&
    !pauseRefresh && !showDetailDialog && !deleteTaskInfo;
  useVisibleInterval(pollTasks, polling ? pollingDelay(tasks) : null);

  // 删除任务
  const handleDelete = async (taskID: string, deleteFiles: boolean = false) => {
    try {
      await magnetAPI.deleteTask(taskID, deleteFiles);
      toast({
        title: "删除成功",
        description: `磁力任务已删除${deleteFiles ? "（包含相关文件）" : ""}`,
      });
      refreshAfterChange();
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "删除失败",
        description: description,
        variant: "destructive",
      });
    }
  };

  // 显示删除确认对话框
  const showDeleteConfirmation = (taskID: string, taskName: string) => {
    setDeleteTaskInfo({ taskID, taskName, deleteFiles: false });
  };

  // 显示任务详情
  const showTaskDetail = (taskID: string) => {
    setSelectedTaskID(taskID);
    setShowDetailDialog(true);
  };

  // 转移文件
  const handleTransfer = async (task: DownloadTaskSummary) => {
    try {
      await subscriptionAPI.transferTorrent(task.torrent.hash);
      toast({
        title: "转移成功",
        description: "文件转移已完成",
      });
      setFinishedTransfers(ids => [...ids, task.taskID]);
    } catch (error) {
      const description = extractErrorMessage(error);
      toast({
        title: "转移失败",
        description: description,
        variant: "destructive",
      });
    }
  };

  useEffect(() => {
    fetchTasks();
  }, [fetchTasks]);

  useEffect(() => {
    if (refresh) fetchTasks();
  }, [refresh, fetchTasks]);

  // 监听 openTaskID 变化，自动打开任务详情
  useEffect(() => {
    if (openTaskID) {
      setSelectedTaskID(openTaskID);
      setShowDetailDialog(true);
    }
  }, [openTaskID]);

  // 渲染分页
  const totalPages = Math.ceil(total / pageSize);
  const renderPagination = () => {
    const pages: number[] = [];
    const maxVisiblePages = 5;
    let startPage = Math.max(1, currentPage - Math.floor(maxVisiblePages / 2));
    const endPage = Math.min(totalPages, startPage + maxVisiblePages - 1);

    if (endPage - startPage < maxVisiblePages - 1) {
      startPage = Math.max(1, endPage - maxVisiblePages + 1);
    }

    for (let i = startPage; i <= endPage; i++) {
      pages.push(i);
    }

    return (
      <Pagination>
        <PaginationContent>
          <PaginationItem>
            <PaginationPrevious
              onClick={() => setCurrentPage((p) => Math.max(1, p - 1))}
              className={
                currentPage === 1
                  ? "pointer-events-none opacity-50"
                  : "cursor-pointer"
              }
            />
          </PaginationItem>

          {startPage > 1 && (
            <>
              <PaginationItem>
                <PaginationLink
                  onClick={() => setCurrentPage(1)}
                  className="cursor-pointer"
                >
                  1
                </PaginationLink>
              </PaginationItem>
              {startPage > 2 && (
                <PaginationItem>
                  <PaginationEllipsis />
                </PaginationItem>
              )}
            </>
          )}

          {pages.map((page) => (
            <PaginationItem key={page}>
              <PaginationLink
                onClick={() => setCurrentPage(page)}
                isActive={currentPage === page}
                className="cursor-pointer"
              >
                {page}
              </PaginationLink>
            </PaginationItem>
          ))}

          {endPage < totalPages && (
            <>
              {endPage < totalPages - 1 && (
                <PaginationItem>
                  <PaginationEllipsis />
                </PaginationItem>
              )}
              <PaginationItem>
                <PaginationLink
                  onClick={() => setCurrentPage(totalPages)}
                  className="cursor-pointer"
                >
                  {totalPages}
                </PaginationLink>
              </PaginationItem>
            </>
          )}

          <PaginationItem>
            <PaginationNext
              onClick={() => setCurrentPage((p) => Math.min(totalPages, p + 1))}
              className={
                currentPage === totalPages
                  ? "pointer-events-none opacity-50"
                  : "cursor-pointer"
              }
            />
          </PaginationItem>
        </PaginationContent>
      </Pagination>
    );
  };

  // 判断是否显示下载进度
  const isDownloading = (task: DownloadTaskSummary) => {
    return (
      task.status === TaskStatusSet.InitSuccess &&
      task.downloadStatus === TorrentStatusSet.Downloading &&
      task.progress > 0
    );
  };

  const renderContent = () => (
    <div className="space-y-4 flex flex-col h-full">
      {/* 任务列表 */}
      <div className="flex-1 space-y-3 overflow-auto">
        {loading && tasks.length === 0 && (
          <div className="flex h-64 items-center justify-center text-muted-foreground">加载中...</div>
        )}
        {tasks.map((task) => (
          <Card
            key={task.taskID}
            className="anime-card hover:shadow-lg transition-shadow cursor-pointer"
            onClick={() => showTaskDetail(task.taskID)}
          >
            <CardContent className={isMobile ? "p-3" : "p-4"}>
              <div className="flex items-start gap-3">
                {/* 种子信息 */}
                <div className="flex-1 min-w-0 space-y-2">
                  {/* 种子名称 + 图标 */}
                  <div className="flex items-start gap-2">
                    <div className="flex-shrink-0 mt-0.5">
                      {renderTypeIcon(task.downloadType)}
                    </div>
                    <div
                      className={`font-semibold flex-1 min-w-0 ${
                        isMobile ? "text-sm line-clamp-2" : "text-base"
                      }`}
                    >
                      {task.torrent.name}
                    </div>
                  </div>

                  {/* 状态标签 + 元数据标签 */}
                  <div className="flex items-center gap-1.5 flex-wrap">
                    {(() => {
                      const { color, text, Icon } = getTaskStatus(
                        task.status,
                        task.downloadStatus
                      );

                      const badge = (
                        <Badge
                          className={`${color} text-white whitespace-nowrap flex items-center gap-1 ${
                            isMobile ? "text-xs px-1.5 py-0" : ""
                          }`}
                        >
                          <Icon
                            className={isMobile ? "w-2.5 h-2.5" : "w-3 h-3"}
                          />
                          {text}
                        </Badge>
                      );

                      // 如果是转移错误且有错误详情，使用 Tooltip 包裹
                      if (
                        task.status === TaskStatusSet.InitSuccess &&
                        task.downloadStatus ===
                          TorrentStatusSet.TransferredError &&
                        task.downloadStatusDetail
                      ) {
                        return (
                          <TooltipProvider>
                            <Tooltip>
                              <TooltipTrigger asChild>{badge}</TooltipTrigger>
                              <TooltipContent className="max-w-md">
                                {task.downloadStatusDetail}
                              </TooltipContent>
                            </Tooltip>
                          </TooltipProvider>
                        );
                      }

                      return badge;
                    })()}
                    {task.meta?.chineseName && (
                      <Badge
                        variant="secondary"
                        className={`whitespace-nowrap ${
                          isMobile ? "text-xs px-1.5 py-0" : ""
                        }`}
                      >
                        {task.meta.chineseName}
                      </Badge>
                    )}
                    {task.meta?.year && (
                      <Badge
                        variant="secondary"
                        className={`whitespace-nowrap ${
                          isMobile ? "text-xs px-1.5 py-0" : ""
                        }`}
                      >
                        {task.meta.year}
                      </Badge>
                    )}
                    {task.meta?.releaseGroup && (
                      <Badge
                        variant="secondary"
                        className={`whitespace-nowrap ${
                          isMobile ? "text-xs px-1.5 py-0" : ""
                        }`}
                      >
                        {task.meta.releaseGroup}
                      </Badge>
                    )}
                  </div>

                  {/* 下载进度条（仅下载中时显示） */}
                  {isDownloading(task) && (
                    <>
                      <Progress value={task.progress * 100} className="h-1.5" />
                      <div
                        className={`flex items-center justify-between text-muted-foreground ${
                          isMobile ? "text-[10px]" : "text-xs"
                        }`}
                      >
                        <span>{Math.round(task.progress * 100)}%</span>
                        {isMobile ? (
                          <span>{formatFileSize(task.downloadSpeed)}/s</span>
                        ) : (
                          <span>
                            {formatFileSize(task.downloadSpeed)}/s{" "}
                            {formatFileSize(task.torrent.size * task.progress)}{" "}
                            / {formatFileSize(task.torrent.size)}
                          </span>
                        )}
                      </div>
                    </>
                  )}

                  {/* 种子大小 */}
                  {!isDownloading(task) && (
                    <div
                      className={`text-muted-foreground ${
                        isMobile ? "text-[10px]" : "text-xs"
                      }`}
                    >
                      {task.torrent.size > 0
                        ? formatFileSize(task.torrent.size)
                        : "未知大小"}
                    </div>
                  )}
                </div>

                {/* 操作按钮 */}
                <div className="flex-shrink-0 flex flex-col gap-1.5">
                  {/* 转移按钮 */}
                  {canTransfer(task) && (
                    <TooltipProvider>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            size="icon"
                            variant="ghost"
                            className={`rounded-full ${
                              isMobile ? "h-7 w-7" : "h-8 w-8"
                            }`}
                            onClick={(e) => {
                              e.stopPropagation();
                              handleTransfer(task);
                            }}
                          >
                            <ArrowUpFromLine
                              className={isMobile ? "h-3.5 w-3.5" : "h-4 w-4"}
                            />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent>转移文件</TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}

                  {/* 删除按钮 */}
                  <TooltipProvider>
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <Button
                          size="icon"
                          variant="ghost"
                          className={`rounded-full hover:bg-destructive/10 ${
                            isMobile ? "h-7 w-7" : "h-8 w-8"
                          }`}
                          onClick={(e) => {
                            e.stopPropagation();
                            showDeleteConfirmation(
                              task.taskID,
                              task.torrent.name
                            );
                          }}
                        >
                          <Trash2
                            className={`text-muted-foreground hover:text-destructive ${
                              isMobile ? "h-3.5 w-3.5" : "h-4 w-4"
                            }`}
                          />
                        </Button>
                      </TooltipTrigger>
                      <TooltipContent>删除任务</TooltipContent>
                    </Tooltip>
                  </TooltipProvider>
                </div>
              </div>
            </CardContent>
          </Card>
        ))}
      </div>

      {/* 分页控件 */}
      <div
        className={`flex-shrink-0 flex items-center border-t ${
          isMobile ? "flex-col gap-3 py-3" : "flex-row justify-between py-4"
        }`}
      >
        <div className="flex items-center gap-2">
          <span className="text-sm text-muted-foreground">每页显示</span>
          <Select
            value={pageSize.toString()}
            onValueChange={(value) => {
              setPageSize(Number(value));
              setCurrentPage(1);
            }}
          >
            <SelectTrigger className="w-20">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="10">10</SelectItem>
              <SelectItem value="20">20</SelectItem>
              <SelectItem value="50">50</SelectItem>
            </SelectContent>
          </Select>
          <span className="text-sm text-muted-foreground">条</span>
        </div>

        {totalPages > 1 && <div>{renderPagination()}</div>}
      </div>
    </div>
  );

  // 删除确认对话框
  const renderDeleteDialog = () => {
    if (!deleteTaskInfo) return null;
    const setDeleteFiles = (deleteFiles: boolean) =>
      setDeleteTaskInfo({ ...deleteTaskInfo, deleteFiles });

    return (
      <AlertDialog
        open
        onOpenChange={(open) => {
          if (!open) setDeleteTaskInfo(null);
        }}
      >
        <AlertDialogContent
          onClick={(e) => e.stopPropagation()}
          className="w-[95vw] max-w-md p-4 md:p-6"
        >
          <AlertDialogHeader>
            <AlertDialogTitle className="text-lg md:text-xl">
              确认删除任务
            </AlertDialogTitle>
            <AlertDialogDescription className="text-sm mt-2 break-words">
              你确定要删除磁力任务{" "}
              <strong className="break-all">{deleteTaskInfo.taskName}</strong>{" "}
              吗？此操作无法撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>

          <div
            className="flex items-center space-x-2 py-4"
            onClick={(e) => e.stopPropagation()}
          >
            <Checkbox
              id="delete-files-option"
              checked={deleteTaskInfo.deleteFiles}
              onCheckedChange={(checked) => setDeleteFiles(checked === true)}
            />
            <div
              className="cursor-pointer select-none text-sm"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                setDeleteFiles(!deleteTaskInfo.deleteFiles);
              }}
            >
              同时删除已下载的文件及其相关文件
            </div>
          </div>

          <AlertDialogFooter className="flex-col space-y-2 sm:space-y-0 sm:flex-row">
            <AlertDialogCancel className="mt-2 sm:mt-0">
              取消
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={() => handleDelete(deleteTaskInfo.taskID, deleteTaskInfo.deleteFiles)}
              disabled={loading}
              className="bg-destructive hover:bg-destructive/90"
            >
              {loading && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    );
  };

  return (
    <>
      {renderContent()}
      {renderDeleteDialog()}
      <MagnetDetailDialog
        taskID={selectedTaskID}
        open={showDetailDialog}
        onOpenChange={setShowDetailDialog}
        onUpdated={refreshAfterChange}
      />
    </>
  );
}
