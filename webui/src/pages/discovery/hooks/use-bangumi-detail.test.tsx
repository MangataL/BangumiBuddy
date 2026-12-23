// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";

import { discoveryAPI } from "@/api/discovery";
import { useBangumiDetail, useGroupResources } from "./use-bangumi-detail";

it("关闭详情和收起资源组时取消尚未返回的 HTTP 请求", async () => {
  const client = new QueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const preview = vi
    .spyOn(discoveryAPI, "getPreview")
    .mockImplementation(() => new Promise(() => {}));
  const resources = vi
    .spyOn(discoveryAPI, "getGroupResources")
    .mockImplementation(() => new Promise(() => {}));
  try {
    const detail = renderHook(
      (id: string | undefined) => useBangumiDetail("mikan", id),
      {
        initialProps: "35" as string | undefined,
        wrapper,
      }
    );
    await waitFor(() => expect(preview).toHaveBeenCalledTimes(1));
    const signal = preview.mock.calls[0][2];
    expect(signal.aborted).toBe(false);
    detail.rerender(undefined);
    expect(signal.aborted).toBe(true);
    detail.unmount();

    const group = renderHook(() => useGroupResources("anibt", "35", "stars"), {
      wrapper,
    });
    await waitFor(() => expect(resources).toHaveBeenCalledTimes(1));
    const groupSignal = resources.mock.calls[0][4];
    expect(groupSignal.aborted).toBe(false);
    group.unmount();
    expect(groupSignal.aborted).toBe(true);
  } finally {
    act(() => client.clear());
    vi.restoreAllMocks();
  }
});
