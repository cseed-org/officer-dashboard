import type { BuildspaceActivity, BuildspaceProject } from "../../../lib/contracts";
import { Badge } from "../../components/kit";
import { PeopleChip } from "../../components/PeopleTable";

type Stage = BuildspaceProject["stage"];

/** Only the stages that need a glance get a colour; the rest stay neutral. */
const TONE: Partial<Record<Stage, "attention" | "positive">> = { "At risk": "attention", Shipped: "positive" };
const HUE = { attention: "amber", positive: "green" } as const;

/** A project's stage in a table, a record or the portal. */
export const StageBadge = ({ stage }: { stage: Stage }) => <Badge tone={TONE[stage] ?? "neutral"}>{stage}</Badge>;

/** The same among a card's chips. */
export function StageChip({ stage }: { stage: Stage }) {
  const tone = TONE[stage];
  return <PeopleChip hue={tone && HUE[tone]}>{stage}</PeopleChip>;
}

const ACTIVITY = {
  "on-track": ["positive", "On track"],
  "needs-help": ["attention", "Needs help"],
  open: ["attention", "Open"],
  resolved: ["neutral", "Resolved"],
} as const;

/** The state of a timeline entry. A purchase linked to Finance has its request's status instead. */
export function ActivityBadge({ status }: { status: BuildspaceActivity["status"] }) {
  const [tone, label] = ACTIVITY[status];
  return <Badge tone={tone}>{label}</Badge>;
}
