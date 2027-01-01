import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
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
  permissions: z.array(z.object({
    scope: z.string().min(1),
    label: z.string().min(1),
    description: z.string().min(1),
  })).nonempty(),
  ticket: z.string().min(1),
});
const result = z.object({ redirect_uri: z.string().url() });

type Decision = {
  decision: "allow" | "deny";
  ticket: string;
  scopes?: string[];
};

function ConsentControls({ details, submitted, failed, onDecision }: {
  details: z.infer<typeof preview>;
  submitted: boolean;
  failed: boolean;
  onDecision: (input: Decision) => void;
}) {
  const [selected, setSelected] = useState<string[]>(() =>
    details.permissions.map((p) => p.scope).filter((scope) => scope === "library:read")
  );
  return (
    <>
      <CardContent className="space-y-4">
        <dl className="space-y-2 text-sm">
          <div>
            <dt className="text-muted-foreground">客户端标识</dt>
            <dd className="break-all" dir="ltr">{details.client_id}</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">授权后返回</dt>
            <dd className="break-all" dir="ltr">{details.redirect_uri}</dd>
          </div>
        </dl>
        <fieldset disabled={submitted}>
          <legend className="mb-2 text-sm font-medium">选择允许的操作</legend>
          <div className="max-h-[46dvh] divide-y overflow-y-auto rounded-md border">
            {details.permissions.map((p) => (
              <label key={p.scope} className="flex cursor-pointer items-start gap-3 p-3 text-sm">
                <input type="checkbox" value={p.scope} checked={selected.includes(p.scope)}
                  className="mt-1 shrink-0 accent-primary"
                  onChange={(event) => {
                    const checked = event.target.checked;
                    setSelected((current) => checked ? [...current, p.scope] : current.filter((scope) => scope !== p.scope));
                  }}
                />
                <span>
                  <span className="block font-medium">{p.label}</span>
                  <span className="text-muted-foreground">{p.description}</span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
        {failed && <p role="alert" className="text-sm text-destructive">授权请求未能完成，请返回客户端重新连接。</p>}
      </CardContent>
      <CardFooter className="justify-end gap-2">
        <Button variant="outline" disabled={submitted}
          onClick={() => onDecision({ decision: "deny", ticket: details.ticket })}>拒绝</Button>
        <Button disabled={submitted || selected.length === 0}
          onClick={() => onDecision({ decision: "allow", ticket: details.ticket, scopes: selected })}>允许所选操作</Button>
      </CardFooter>
    </>
  );
}

export default function MCPConsent() {
  const { search } = useLocation();
  const framed = window.self !== window.top;
  const request = useQuery({
    queryKey: ["mcp-consent", search],
    queryFn: async ({ signal }) =>
      preview.parse(await http.get<unknown>(consentEndpoint + search, { signal })),
    retry: false,
    refetchOnWindowFocus: false,
    gcTime: 0,
    enabled: !framed,
  });
  const decision = useMutation({
    mutationFn: async (input: Decision) =>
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
            <img src="/favicon.ico?v=1" alt="" className="h-8 w-8" />
            BangumiBuddy
          </div>
          <CardTitle>授权 MCP 客户端</CardTitle>
          {details && (
            <CardDescription className="break-words">
              <bdi>{details.client_name || "MCP 客户端"}</bdi> 请求访问你的 BangumiBuddy 实例。
            </CardDescription>
          )}
        </CardHeader>
        {status && <CardContent role={request.isError ? "alert" : "status"}>{status}</CardContent>}
        {!status && details && (
          <ConsentControls key={details.ticket} details={details} submitted={submitted}
            failed={decision.isError} onDecision={decision.mutate} />
        )}
      </Card>
    </main>
  );
}
