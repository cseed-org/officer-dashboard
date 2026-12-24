import type { Contact } from "../../../lib/contracts";
import { contactDraftKey } from "../../../lib/drafts";

export const blank = {
  hasSpokenForUs: false,
  clubSupport: false,
  name: "",
  org: "",
  role: "",
  type: "speaker" as Contact["type"],
  topics: "",
  email: "",
  linkedin: "",
  notes: "",
  eventIds: [] as string[],
};
export type Draft = typeof blank;
export const draftOf = (c: Contact): Draft => ({
  hasSpokenForUs: c.hasSpokenForUs,
  clubSupport: c.clubSupport,
  name: c.name,
  org: c.org,
  role: c.role,
  type: c.type,
  topics: c.topics.join(", "),
  email: c.email,
  linkedin: c.linkedin,
  notes: c.notes,
  eventIds: c.events.map((e) => e.id),
});

export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** A new contact set aside with Keep draft: in this tab only, per person, as design requests do. */
export const readDraft = (userId: string): Draft | null => {
  try {
    const raw = sessionStorage.getItem(contactDraftKey(userId));
    return raw ? { ...blank, ...(JSON.parse(raw) as Partial<Draft>) } : null;
  } catch {
    return null;
  }
};
export const writeDraft = (userId: string, draft: Draft | null) => {
  try {
    if (draft) sessionStorage.setItem(contactDraftKey(userId), JSON.stringify(draft));
    else sessionStorage.removeItem(contactDraftKey(userId));
  } catch {
    /* storage blocked: the draft lasts until this page is left */
  }
};
