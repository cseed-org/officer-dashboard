import type { Contact } from "../../../lib/contracts";
import { contactDraftKey } from "../../../lib/drafts";

export const blank = {
  hasSpokenForUs: false,
  name: "",
  org: "",
  role: "",
  types: ["speaker"],
  topics: "",
  email: "",
  linkedin: "",
  notes: "",
  eventIds: [] as string[],
};
export type Draft = typeof blank;
export const draftOf = (c: Contact): Draft => ({
  hasSpokenForUs: c.hasSpokenForUs,
  name: c.name,
  org: c.org,
  role: c.role,
  types: c.types,
  topics: c.topics.join(", "),
  email: c.email,
  linkedin: c.linkedin,
  notes: c.notes,
  eventIds: c.events.map((e) => e.id),
});

export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** A draft kept before contacts had several types has one `type` ("both" was two) and a club support mark. */
function typesOfOld({ type, clubSupport }: { type?: string; clubSupport?: boolean }): string[] {
  const types = type === "both" ? ["speaker", "mentor"] : type ? [type] : blank.types;
  return clubSupport ? [...types, "club_support"] : types;
}

/** A new contact set aside with Keep draft: in this tab only, per person, as design requests do. */
export const readDraft = (userId: string): Draft | null => {
  try {
    const raw = sessionStorage.getItem(contactDraftKey(userId));
    if (!raw) return null;
    const { type, clubSupport, ...kept } = JSON.parse(raw) as Partial<Draft> & { type?: string; clubSupport?: boolean };
    return { ...blank, types: typesOfOld({ type, clubSupport }), ...kept };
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
