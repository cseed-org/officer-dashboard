/** As drawn: "Awaiting reply", "Follow up". */
export const outcomeLabel = (s: string) => s.charAt(0).toUpperCase() + s.slice(1).replaceAll("_", " ");
export const label = (s: string) =>
  s === "linkedin" ? "LinkedIn" : s
    .split("_")
    .map((w) => w[0]!.toUpperCase() + w.slice(1))
    .join(" ");
