# Two records of one member

Somebody who registered twice has two member records. Merging makes one of them. You need **Edit officers**.
When an officer account has an email of either record, you also need **Deactivate accounts**, and for an owner's
account only an owner can do it. Connected agents can't merge.

## Merge

1. Open **Members**. Under **Needs review**, *Possible duplicates* lists records that may be one person. Choose
   **Compare and merge**. If a pair isn't listed, open one of the two profiles, then **⋯ → Merge with…**, and pick
   the other record.
2. Choose which record stays, and which values are right where the two differ. Nothing changes yet. The membership
   agreement, demographics and details only the membership site stores always come from the record that stays. The
   other record's are gone for good after 30 days, and the page doesn't say whether they differ.
3. Choose **Review the merge** and read all of it: the member as they will be, their emails, and what moves.
4. Choose **Merge members**. The other record is deleted from the member database. Its events, Launchpad builders,
   officer links and rows in other tables of the member database, such as its school addresses, belong to the member
   who stays. So nobody can sign up again with either address.

A member can have one sign-up form. When both records have one, the form of the record that stays is kept. The other is
deleted from the member database, and is gone for good after 30 days; Undo puts it back until then. When only the other
record has a form, it moves.

If they are two people, choose **Not the same person** instead.

**The first time,** try it with two made-up members: register both on the real membership site, merge them, and undo
it. That needs two school addresses that can receive mail and that no member has. An address with a `+tag` counts as
the same address as without it. If you don't have two, merge a real pair that you are sure is one person, then look at
the member, and undo it if anything is off.

## Undo

You have 30 days. Open the member's profile, then **About → Merged record → Undo**. Both records come back, and the
page says first what can't go back as it was.

While the name, the join date or a detail that the merge changed is edited, Undo is refused. Put it back as the merge
left it, and it works again. The review names what counts for these two; it can be any detail. If the merge changed the
potential alum mark, changing that again ends the Undo for good, and the page asks first.

Until the 30 days are over, the member can't be removed unless you undo the merge first.

Undo is also refused when a row that came with the merge was changed or deleted in the member database since, or when
someone else has a form with the old form's ID.

## When it is refused

The page says why, and nothing is changed. When the member database itself is in the way, it names the trigger or the
table, for whoever runs the membership site. Merging works with triggers that only check or only count, and with linked
tables where a member can have any number of rows. When the record that goes is named as the original by a third one,
keep that record instead, or merge the third one first.

After a merge, the next merge of the same member has to wait until the 30 days are over. So three records of one person
take two merges with that wait in between, whichever goes first.

## When Cloudflare doesn't confirm it

The profile then says that the merge, or its Undo, isn't confirmed. This also happens when Cloudflare refuses. Both
original records are saved. The dashboard checks again by itself, and until it is settled neither record can be
changed. It usually takes about ten minutes. Don't try again in the meantime.

If it stopped half way, an admin with **Edit officers** finds **See what was found** on the profile.
