import { Component, Suspense, type ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";

// 服务升级后旧页面引用的分包可能已不存在，保留刷新入口。
export class LazyBoundary extends Component<{ children: ReactNode }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (this.state.failed) {
      return (
        <div role="alert" className="fixed inset-0 z-50 flex items-center justify-center gap-3 bg-background/80">
          加载失败
          <Button onClick={() => window.location.reload()}>刷新页面</Button>
        </div>
      );
    }
    return (
      <Suspense
        fallback={
          <div role="status" className="fixed inset-0 z-50 grid place-items-center bg-background/50">
            <Loader2 className="h-6 w-6 animate-spin" />
            <span className="sr-only">加载中</span>
          </div>
        }
      >
        {this.props.children}
      </Suspense>
    );
  }
}
