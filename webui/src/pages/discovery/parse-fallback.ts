export function extractBangumiNameFromParseError(message: string): string {
  const match = message.match(/番剧名称:\s*(.+)$/);
  return match?.[1]?.trim() ?? "";
}

export function isTMDBMatchFailure(message: string): boolean {
  return message.includes("未搜索到番剧");
}

export function resolveDiscoveryBangumiName(
  detailName: string | undefined,
  selectedName: string,
  errorMessage: string
): string {
  return (
    detailName || selectedName || extractBangumiNameFromParseError(errorMessage)
  );
}
