import type { ReleaseGroupCandidate } from "@/api/discovery";

export function orderReleaseGroups(
  groups: ReleaseGroupCandidate[]
): ReleaseGroupCandidate[] {
  return [
    ...groups.filter((group) => group.subscribed),
    ...groups.filter((group) => !group.subscribed),
  ];
}
