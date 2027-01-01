import { expect, test } from "@playwright/test";
import { createTestJwt } from "./helpers/auth";

test.describe("认证与路由守卫", () => {
  test("未登录访问受保护页面会跳转登录页，登录后返回原路由", async ({
    page,
  }) => {
    const accessToken = createTestJwt(3600);
    const refreshToken = createTestJwt(86400);

    await page.route("**/apis/v1/system/upgrade", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          currentVersion: "v1.0.0",
          releases: [],
          pendingActions: [],
        }),
      });
    });

    await page.route("**/apis/v1/magnets**", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ tasks: [], total: 0 }),
      });
    });

    await page.route("**/apis/v1/token", async (route) => {
      const body = route.request().postData() ?? "";
      const params = new URLSearchParams(body);
      if (
        params.get("username") === "admin" &&
        params.get("password") === "secret123"
      ) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            access_token: accessToken,
            refresh_token: refreshToken,
            token_type: "Bearer",
          }),
        });
        return;
      }

      await route.fulfill({
        status: 401,
        contentType: "application/json",
        body: JSON.stringify({
          error_description: "用户名或密码错误",
        }),
      });
    });

    await page.goto("/download");
    await expect(page).toHaveURL(/\/login\?redirect=%2Fdownload/);

    await expect(page.getByRole("img", { name: "Logo" })).toHaveJSProperty("naturalWidth", 256);
    await page.getByLabel("用户名").fill("admin");
    await page.getByLabel("密码").fill("wrong-pass");
    await page.getByRole("button", { name: "登录" }).click();

    await expect(page.getByText("登录失败")).toBeVisible();
    await expect(page.getByText("用户名或密码错误")).toBeVisible();

    await page.getByLabel("密码").fill("secret123");
    await page.getByRole("button", { name: "登录" }).click();

    await expect(page).toHaveURL(/\/download$/);
    await expect(page.getByRole("heading", { name: "磁力下载" })).toBeVisible();
  });
});
