import { expect, test } from "@playwright/test";
import { seedAuthenticatedSession } from "./helpers/auth";

const consentPreview = {
  client_name: "Grok Bot",
  client_id: "client_e2e_123",
  redirect_uri: "http://127.0.0.1:4173/login?consent_done=1",
  permissions: [
    {
      scope: "library:read",
      label: "读取媒体库",
      description: "查看订阅、磁力任务和字幕匹配预览",
    },
    {
      scope: "library:write",
      label: "写入媒体库",
      description: "上传字幕、转移文件或修改订阅",
    },
  ],
  ticket: "ticket-e2e-001",
};

test.describe("MCP OAuth 授权同意页", () => {
  test.beforeEach(async ({ page }) => {
    await seedAuthenticatedSession(page);
  });

  test("默认勾选 library:read，追加写入权限并批准授权", async ({ page }) => {
    let submittedBody: Record<string, unknown> | null = null;

    await page.route("**/apis/v1/mcp-oauth/consent**", async (route) => {
      if (route.request().method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(consentPreview),
        });
        return;
      }

      submittedBody = route.request().postDataJSON() as Record<string, unknown>;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          redirect_uri: consentPreview.redirect_uri,
        }),
      });
    });

    await page.goto("/mcp-consent?ticket=ticket-e2e-001");

    await expect(page.getByText("授权 MCP 客户端")).toBeVisible();
    await expect(page.locator("main img")).toHaveJSProperty("naturalWidth", 256);
    await expect(page.getByText("Grok Bot")).toBeVisible();

    const readCheckbox = page.locator('input[type="checkbox"][value="library:read"]');
    const writeCheckbox = page.locator('input[type="checkbox"][value="library:write"]');
    await expect(readCheckbox).toBeChecked();
    await expect(writeCheckbox).not.toBeChecked();

    await writeCheckbox.check();
    await page.getByRole("button", { name: "允许所选操作" }).click();

    await expect(page).toHaveURL(/consent_done=1/);
    expect(submittedBody).toEqual({
      decision: "allow",
      ticket: "ticket-e2e-001",
      scopes: ["library:read", "library:write"],
    });
  });

  test("拒绝授权提交 deny 决策并跳转回调地址", async ({ page }) => {
    let submittedBody: Record<string, unknown> | null = null;

    await page.route("**/apis/v1/mcp-oauth/consent**", async (route) => {
      if (route.request().method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(consentPreview),
        });
        return;
      }

      submittedBody = route.request().postDataJSON() as Record<string, unknown>;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          redirect_uri: "http://127.0.0.1:4173/login?consent_denied=1",
        }),
      });
    });

    await page.goto("/mcp-consent?ticket=ticket-e2e-001");
    await page.getByRole("button", { name: "拒绝" }).click();

    await expect(page).toHaveURL(/consent_denied=1/);
    expect(submittedBody).toEqual({
      decision: "deny",
      ticket: "ticket-e2e-001",
    });
  });
});
