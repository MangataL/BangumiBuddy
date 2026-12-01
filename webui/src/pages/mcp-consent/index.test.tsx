// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { http } from "@/api";
import MCPConsent from "./index";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function openConsent(scopes: string[]) {
  vi.spyOn(http, "get").mockResolvedValue({
    client_id: "reader", client_name: "Reader", redirect_uri: "https://client.example/callback",
    ticket: "ticket", permissions: scopes.map((scope) => ({ scope, label: scope, description: "说明" })),
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter><MCPConsent /></MemoryRouter>
    </QueryClientProvider>
  );
}

it("默认只勾选查看权限，也可以单独授权实例管理", async () => {
  const submit = vi.spyOn(http, "post").mockRejectedValue(new Error("test response"));
  openConsent(["library:read", "library:write", "instance:admin"]);
  const read = await screen.findByRole("checkbox", { name: /library:read/, checked: true });
  expect(screen.getAllByRole("checkbox", { checked: true })).toHaveLength(1);
  fireEvent.click(read);
  fireEvent.click(screen.getByRole("checkbox", { name: /instance:admin/ }));
  fireEvent.click(screen.getByRole("button", { name: "允许所选操作" }));
  await waitFor(() => expect(submit).toHaveBeenCalledWith("/mcp-oauth/consent", {
    ticket: "ticket", decision: "allow", scopes: ["instance:admin"],
  }));
});

it("只请求管理权限时需要主动勾选才能授权", async () => {
  openConsent(["library:write"]);
  const write = await screen.findByRole("checkbox", { name: /library:write/, checked: false });
  const allow = screen.getByRole("button", { name: "允许所选操作" });
  expect(allow.hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByRole("checkbox")).toHaveLength(1);
  fireEvent.click(write);
  expect(allow.hasAttribute("disabled")).toBe(false);
});
