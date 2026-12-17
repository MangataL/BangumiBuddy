import type { Page } from "@playwright/test";

function base64UrlEncode(value: string): string {
  return Buffer.from(value, "utf8")
    .toString("base64")
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/g, "");
}

export function createTestJwt(expiresInSeconds = 3600): string {
  const now = Math.floor(Date.now() / 1000);
  const header = base64UrlEncode(JSON.stringify({ alg: "HS256", typ: "JWT" }));
  const payload = base64UrlEncode(
    JSON.stringify({
      sub: "e2e-user",
      iat: now,
      exp: now + expiresInSeconds,
    })
  );
  return `${header}.${payload}.e2e-signature`;
}

export async function seedAuthenticatedSession(page: Page): Promise<void> {
  const accessToken = createTestJwt(3600);
  const refreshToken = createTestJwt(86400);

  await page.addInitScript(
    ({ access, refresh }) => {
      window.localStorage.setItem(
        "auth_tokens",
        JSON.stringify({ accessToken: access, refreshToken: refresh })
      );
      window.sessionStorage.removeItem("session_auth_tokens");
    },
    { access: accessToken, refresh: refreshToken }
  );

  // Catch-all registered first (lowest priority) so unstubbed API calls never leak to localhost:6937
  await page.route("**/apis/**", async (route) => {
    await route.fulfill({
      status: 404,
      contentType: "application/json",
      body: JSON.stringify({
        message: `Unstubbed E2E API route: ${route.request().method()} ${route.request().url()}`,
      }),
    });
  });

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
}
