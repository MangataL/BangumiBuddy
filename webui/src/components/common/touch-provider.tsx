import type { PropsWithChildren } from "react";
import { TouchContext } from "@/contexts/touch";
import { useMobile } from "@/hooks/useMobile";

// 入口只需要共享当前布局。悬浮提示和触摸弹层随使用它们的页面加载。
export function TouchProvider({ children }: PropsWithChildren) {
  const mobile = useMobile();
  return <TouchContext.Provider value={mobile}>{children}</TouchContext.Provider>;
}
