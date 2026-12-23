import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";

import {
  DISCOVERY_SEARCH_PAGE_SIZE,
  discoveryAPI,
  type DiscoverySource,
  type SearchDiscoveryResp,
} from "@/api/discovery";
import { useCatalogQuery } from "./use-catalog-query";

const emptySearch: SearchDiscoveryResp = {
  bangumis: [],
  resources: [],
  bangumiTotal: 0,
  resourceTotal: 0,
  resourcePage: 1,
  resourcePageSize: DISCOVERY_SEARCH_PAGE_SIZE,
};

export function useDiscoverySearch(source: DiscoverySource) {
  const client = useQueryClient();
  const [query, setQuery] = useState("");
  const [submittedQuery, setSubmittedQuery] = useState("");
  const [page, setPage] = useState(1);
  const searchKey = ["discovery", source, "search", submittedQuery];
  const result = useCatalogQuery(
    [...searchKey, page],
    Boolean(submittedQuery),
    async (signal, refresh) => {
      const data = await discoveryAPI.search(
        source,
        { q: submittedQuery, page, refresh },
        signal
      );
      // Page boundaries can shift when a new release arrives.
      if (refresh && !signal.aborted) {
        client.removeQueries({ queryKey: searchKey, type: "inactive" });
      }
      return data;
    },
    (key) => key[1] === source && key[3] === submittedQuery
  );

  return {
    ...result,
    query,
    setQuery,
    submittedQuery,
    data: result.data ?? emptySearch,
    hasResponse: result.data !== undefined,
    submit: () => {
      const value = query.trim();
      if (value && value === submittedQuery && page === 1) {
        void result.refresh();
        return;
      }
      setSubmittedQuery(value);
      setPage(1);
    },
    setPage,
    findByName: (name: string) => {
      setQuery(name);
      setSubmittedQuery(name.trim());
      setPage(1);
    },
    clear: () => {
      setQuery("");
      setSubmittedQuery("");
      setPage(1);
    },
  };
}
