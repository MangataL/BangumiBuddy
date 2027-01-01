import { useEffect } from "react";

// 前台定时刷新，恢复可见时立即补一次。首次加载由调用方负责。
export function useVisibleInterval(refresh: () => void, delay: number | null) {
  useEffect(() => {
    if (delay === null) return;
    let timer: number | undefined;
    const start = () => {
      timer = window.setInterval(refresh, delay);
    };
    const onVisibilityChange = () => {
      window.clearInterval(timer);
      if (document.hidden) return;
      refresh();
      start();
    };
    if (!document.hidden) start();
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibilityChange);
    };
  }, [refresh, delay]);
}
