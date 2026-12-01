import { queryOptions } from "@tanstack/react-query";
import { http } from "./index";

export interface ReleaseNotes {
  version: string;
  features?: string[];
  fixes?: string[];
  breakingChanges?: string[];
  unread: boolean;
}

export interface UpgradeStatus {
  currentVersion: string;
  previousVersion?: string;
  releases: ReleaseNotes[];
  pendingActions: {
    kind: "scraper-check-cron";
    previousIntervalHours: number;
    checkCron: string;
  }[];
}

export const upgradeAPI = {
  get: () => http.get<UpgradeStatus>("/system/upgrade"),
  acknowledge: (version: string) =>
    http.put<void>("/system/upgrade/acknowledgement", { version }),
};

export const upgradeQuery = queryOptions({
  queryKey: ["system", "upgrade"],
  queryFn: () => upgradeAPI.get(),
});
