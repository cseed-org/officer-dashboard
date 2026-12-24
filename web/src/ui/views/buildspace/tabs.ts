/** The directory tabs. Programs aren't cohort data, so that tab has no count. */
export const DIRECTORY_TABS = ["people", "projects", "mentors", "programs", "invites"] as const;
export type DirectoryTab = (typeof DIRECTORY_TABS)[number];

/** The directory tab in the URL (People when absent or unknown). */
export function directoryTab(qs: URLSearchParams): DirectoryTab {
  const t = qs.get("tab");
  return (DIRECTORY_TABS as readonly string[]).includes(t ?? "") ? (t as DirectoryTab) : "people";
}

/** The layouts a tab offers: the board is projects by stage. */
export const layoutsOf = (tab: DirectoryTab) => (tab === "projects" ? (["table", "cards", "board"] as const) : (["table", "cards"] as const));
export const directoryLayout = (qs: URLSearchParams) => layoutsOf(directoryTab(qs)).find((v) => v === qs.get("view")) ?? "table";

/** The attention filter in the URL. No mentor can be on a project without mentors, so Mentors leaves that one out. */
export function attention(qs: URLSearchParams): string {
  const flag = qs.get("flag") || "";
  return flag === "unmentored" && directoryTab(qs) === "mentors" ? "" : flag;
}

