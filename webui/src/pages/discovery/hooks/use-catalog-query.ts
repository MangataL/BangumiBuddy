import { useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { extractErrorMessage } from "@/utils/error";

// Automatic revalidation can use the server's snapshot. Only an explicit
// refresh asks the source for a new one. Both update the same visible query.
export function useCatalogQuery<T>(
  queryKey: QueryKey,
  enabled: boolean,
  load: (signal: AbortSignal, refresh?: boolean) => Promise<T>,
  keepPrevious?: (key: QueryKey) => boolean
) {
  const client = useQueryClient();
  const query = useQuery({
    queryKey,
    enabled,
    queryFn: ({ signal }) => load(signal),
    retry: false,
    staleTime: 30_000,
    placeholderData: (previous, query) =>
      query && keepPrevious?.(query.queryKey) ? previous : undefined,
  });

  return {
    data: query.data,
    loading: query.isFetching,
    error: query.error ? extractErrorMessage(query.error) : "",
    refresh: () =>
      client.prefetchQuery({
        queryKey,
        queryFn: ({ signal }) => load(signal, true),
        staleTime: 0,
        retry: false,
      }),
  };
}
