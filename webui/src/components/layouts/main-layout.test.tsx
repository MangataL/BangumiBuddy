// @vitest-environment jsdom
import { StrictMode } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, it, expect, vi } from "vitest";
import { configAPI } from "@/api/config";
import { upgradeAPI, type UpgradeStatus } from "@/api/upgrade";
import MainLayout from "./main-layout";

vi.mock("@/contexts/auth", () => ({ useAuth: () => ({ logout: vi.fn() }) }));

const upgrade: UpgradeStatus = {
  currentVersion: "v1.2.6",
  releases: [{
    version: "v1.2.6",
    features: ["补全检查支持 Cron"],
    fixes: ["修复订阅详情闪烁"],
    breakingChanges: ["旧检查间隔已停用"],
    unread: true,
  }],
  pendingActions: [{ kind: "scraper-check-cron", previousIntervalHours: 12, checkCron: "0 1 * * *" }],
};

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  vi.restoreAllMocks();
});

function openApp() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <MemoryRouter><MainLayout>订阅</MainLayout></MemoryRouter>
      </QueryClientProvider>
    </StrictMode>
  );
}

it("显示当前更新和旧设置，稍后再看保留未读，本次会话只弹一次", async () => {
  vi.spyOn(upgradeAPI, "get").mockResolvedValue(upgrade);
  const ack = vi.spyOn(upgradeAPI, "acknowledge").mockResolvedValue();
  const stats = vi.spyOn(configAPI, "getSubtitleFontMetaSetStats");
  openApp();
  const dialog = await screen.findByRole("dialog", { name: "版本更新" });
  expect(within(dialog).getByText(/上次运行的版本未知/)).toBeTruthy();
  expect(within(dialog).getAllByRole("heading", { level: 3 }).map((heading) => heading.textContent))
    .toEqual(["新的功能", "缺陷修复", "破坏性变更"]);
  const breaking = within(dialog).getByRole("heading", { name: "破坏性变更" }).closest("section");
  expect(breaking).not.toBeNull();
  expect(breaking?.textContent).toContain("每 12 小时检查一次，当前每天 01:00 执行");
  fireEvent.click(within(dialog).getByRole("button", { name: "稍后再看" }));
  cleanup();
  openApp();
  await waitFor(() => expect(upgradeAPI.get).toHaveBeenCalledTimes(2));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(ack).not.toHaveBeenCalled();
  expect(stats).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "版本与更新" }));
  expect(await screen.findByRole("dialog", { name: "版本更新" })).toBeTruthy();
});

it("展示上次实际运行版本，只提交本次显示的最新说明版本", async () => {
  const status = {
    ...upgrade,
    currentVersion: "v1.2.7",
    previousVersion: "v1.2.4",
    releases: [
      ...upgrade.releases,
      { version: "v1.2.5", features: ["先前已读的说明"], unread: false },
    ],
  };
  vi.spyOn(upgradeAPI, "get").mockResolvedValue(status);
  const ack = vi.spyOn(upgradeAPI, "acknowledge").mockResolvedValue();
  openApp();
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(/上次运行 v1.2.4，当前运行 v1.2.7/)).toBeTruthy();
  expect(within(dialog).queryByText("先前已读的说明")).toBeNull();
  fireEvent.click(within(dialog).getByRole("button", { name: "标记为已读" }));
  await waitFor(() => expect(ack).toHaveBeenCalledWith("v1.2.6"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("已读时可以通过顶部入口回看更新和待处理事项", async () => {
  vi.spyOn(upgradeAPI, "get").mockResolvedValue({
    ...upgrade,
    releases: upgrade.releases.map((release) => ({ ...release, unread: false })),
  });
  openApp();
  await waitFor(() => expect(upgradeAPI.get).toHaveBeenCalled());
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.click(within(screen.getByRole("banner")).getByRole("button", { name: "版本与更新" }));
  const dialog = await screen.findByRole("dialog", { name: "版本更新" });
  expect(await within(dialog).findByText("补全检查支持 Cron")).toBeTruthy();
  expect(within(dialog).getByRole("link", { name: "设置检查时间" }).getAttribute("href"))
    .toBe("/settings?tab=metadata#scraper-check-cron");
  expect(within(dialog).queryByRole("button", { name: "标记为已读" })).toBeNull();
});
