import { useMutation, useQuery } from "@tanstack/react-query";
import { useLocation } from "react-router-dom";
import { z } from "zod";
import { http } from "@/api";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

const consentEndpoint = "/mcp-oauth/consent";
const preview = z.object({
  client_name: z.string(),
  client_id: z.string().min(1),
  redirect_uri: z.string().url(),
  scopes: z.tuple([z.literal("subscriptions:read")]),
  ticket: z.string().min(1),
});
const result = z.object({ redirect_uri: z.string().url() });

export default function MCPConsent() {
  const { search } = useLocation();
  const framed = window.self !== window.top;
  const request = useQuery({
    queryKey: ["mcp-consent", search],
    queryFn: async ({ signal }) =>
      preview.parse(await http.get<unknown>(consentEndpoint + search, { signal })),
    retry: false,
    gcTime: 0,
    enabled: !framed,
  });
  const decision = useMutation({
    mutationFn: async (input: { decision: "allow" | "deny"; ticket: string }) =>
      result.parse(await http.post<unknown>(consentEndpoint, input)),
    onSuccess: ({ redirect_uri }) => window.location.replace(redirect_uri),
  });
  const details = request.data;
  const submitted = decision.isPending || decision.isSuccess;
  let status;
  if (framed) {
    status = "请在独立的浏览器窗口中打开授权页面。";
  } else if (request.isPending) {
    status = "正在读取授权请求…";
  } else if (request.isError) {
    status = "授权请求无效或已过期，请返回客户端重新连接。";
  }

  return (
    <main className="min-h-screen flex items-center justify-center bg-background p-4">
      <Card className="w-full max-w-md rounded-xl border-primary/10">
        <CardHeader>
          <div className="mb-3 flex items-center gap-2 font-semibold">
            <img src="/logo.png" alt="" className="h-8 w-8" />
            BangumiBuddy
          </div>
          <CardTitle>授权 MCP 客户端</CardTitle>
          {details && (
            <CardDescription className="break-words">
              <bdi>{details.client_name || "MCP 客户端"}</bdi> 请求访问你的番剧订阅。
            </CardDescription>
          )}
        </CardHeader>
        {status && <CardContent role={request.isError ? "alert" : "status"}>{status}</CardContent>}
        {!status && details && (
          <>
            <CardContent className="space-y-4">
              <dl className="space-y-3 text-sm">
                <div>
                  <dt className="text-muted-foreground">客户端标识</dt>
                  <dd className="break-all" dir="ltr">{details.client_id}</dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">授权后返回</dt>
                  <dd className="break-all" dir="ltr">{details.redirect_uri}</dd>
                </div>
              </dl>
              <div className="rounded-lg bg-muted p-3 text-sm">
                <p className="font-medium">读取订阅</p>
                <p className="mt-1 text-muted-foreground">允许客户端查看订阅的番名、季数、启用状态、字幕组及优先级。</p>
              </div>
              {decision.isError && (
                <p role="alert" className="text-sm text-destructive">
                  授权请求未能完成，请返回客户端重新连接。
                </p>
              )}
            </CardContent>
            <CardFooter className="justify-end gap-2">
              <Button
                variant="outline"
                disabled={submitted}
                onClick={() => decision.mutate({ decision: "deny", ticket: details.ticket })}
              >
                拒绝
              </Button>
              <Button
                disabled={submitted}
                onClick={() => decision.mutate({ decision: "allow", ticket: details.ticket })}
              >
                允许读取订阅
              </Button>
            </CardFooter>
          </>
        )}
      </Card>
    </main>
  );
}
