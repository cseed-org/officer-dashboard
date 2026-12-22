/** Where External Contacts keeps a new contact set aside with Keep draft, in this tab only. */
export const contactDraftKey = (userId: string) => `cseed-contact-draft:${userId}`;
/** Where the design request form keeps a new request's text, in this tab only. */
export const designDraftKey = (userId: string) => `cseed-design-draft:${userId}`;

/** On every sign-out: the tab may be someone else's next. */
export function forgetDrafts(userId: string) {
  try {
    sessionStorage.removeItem(contactDraftKey(userId));
    sessionStorage.removeItem(designDraftKey(userId));
  } catch {
    /* storage blocked: nothing was kept */
  }
}
