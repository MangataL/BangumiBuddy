import { useState } from "react";

import { discoveryAPI, type DiscoverySource } from "@/api/discovery";
import { getCurrentSeason } from "../discovery-options";
import { getCurrentWeekday } from "../weekday-schedule";
import { useCatalogQuery } from "./use-catalog-query";

export function useSeasonDiscovery(source: DiscoverySource, enabled: boolean) {
  const [currentWeekday] = useState(() => getCurrentWeekday());
  const [year, setYear] = useState(() => new Date().getFullYear());
  const [season, setSeason] = useState(() => getCurrentSeason());
  const [activeWeekday, setActiveWeekday] = useState(currentWeekday);
  const query = useCatalogQuery(
    ["discovery", source, "season", year, season],
    enabled,
    (signal, refresh) =>
      discoveryAPI.listBangumis(source, { year, season, refresh }, signal)
  );

  return {
    ...query,
    year,
    season,
    activeWeekday,
    currentWeekday,
    setYear,
    setSeason,
    setActiveWeekday,
    bangumis: query.data ?? [],
  };
}
