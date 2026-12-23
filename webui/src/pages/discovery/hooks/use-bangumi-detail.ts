import { useQuery, useInfiniteQuery } from "@tanstack/react-query";

import { discoveryAPI, type DiscoverySource } from "@/api/discovery";

export function useBangumiDetail(source: DiscoverySource, id?: string) {
  return useQuery({
    queryKey: ["discovery", source, "preview", id],
    enabled: Boolean(id),
    queryFn: ({ signal }) => discoveryAPI.getPreview(source, id!, signal),
    retry: false,
    staleTime: 60_000,
  });
}

export function useGroupResources(
  source: DiscoverySource,
  id: string,
  groupID: string
) {
  return useInfiniteQuery({
    queryKey: ["discovery", source, "resources", id, groupID],
    queryFn: ({ signal, pageParam }) =>
      discoveryAPI.getGroupResources(source, id, groupID, pageParam, signal),
    initialPageParam: 0,
    getNextPageParam: (page) => page.nextTake || undefined,
    // Both providers return an increasing prefix, including the previous rows.
    maxPages: 1,
    retry: false,
    staleTime: 5 * 60_000,
  });
}
