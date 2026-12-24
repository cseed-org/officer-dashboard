import type { Contact } from "../../../lib/contracts";
import { PersonFacts, PersonSection } from "../../components/PersonDrawer";
import { PeopleChip } from "../../components/PeopleTable";
import { CONTACT_TYPE_HUE } from "../../../lib/colors";
import { CONTACT_TYPE_LABEL, safeUrl, fmtDate, fmtDateTime, fmtEventDate, eventIsPast } from "../../../lib/format";
import type { usePresence } from "../../../lib/live";
import { RichTextView } from "../../richtext/RichTextView";
import { outcomeLabel, label } from "./labels";

export function ContactOverview({ contact, presence, showNotes }: {
  contact: Contact;
  presence: ReturnType<typeof usePresence>;
  /** Also without notes: someone is writing the first. */
  showNotes: boolean;
}) {
  const linkedin = safeUrl(contact.linkedin);
  return (
    <>
      <PersonSection title="Contact">
        <PersonFacts
          facts={[
            ["Email", contact.email && <a href={`mailto:${contact.email}`}>{contact.email}</a>],
            ["LinkedIn", linkedin && <a href={linkedin} target="_blank" rel="noopener noreferrer">{linkedin.replace(/^https:\/\/(www\.)?/, "")}</a>],
            ["Organization", contact.org],
            ["Role", contact.role],
            ["Type", <><PeopleChip hue={CONTACT_TYPE_HUE[contact.type]}>{CONTACT_TYPE_LABEL[contact.type]}</PeopleChip>{contact.clubSupport && <> <PeopleChip hue="green">Club support</PeopleChip></>}</>],
            ["Has spoken for us", contact.hasSpokenForUs ? "Yes" : "Not yet"],
            ["Topics", contact.topics.join(" · ")],
            ["Last reached out by", contact.lastOutreach && `${contact.lastOutreach.officerName} · ${fmtDate(contact.lastOutreach.date)}`],
          ]}
        />
      </PersonSection>
      {((presence?.lastSaved()?.text ?? contact.notes) || showNotes) && (
        <PersonSection title="Notes">
          <RichTextView value={contact.notes} presence={presence} />
        </PersonSection>
      )}
      <PersonSection title={contact.type === "mentor" ? "Events with us" : "Spoke at"}>
        <span class="stack-tight"><Past c={contact} /></span>
      </PersonSection>
    </>
  );
}

export function OutreachLog({ contact }: { contact: Contact }) {
  return (
    <PersonSection title="Outreach log" data="outreach">
      {contact.outreach.length ? (
        <ol class="timeline">
          {contact.outreach.map((o) => (
            <li key={o.id}>
              <strong>
                {o.officerName} · {fmtDateTime(o.date)}
              </strong>
              <p>
                {label(o.channel)} · {outcomeLabel(o.outcome)}
              </p>
              <RichTextView value={o.note} />
            </li>
          ))}
        </ol>
      ) : (
        <p class="muted">No outreach yet.</p>
      )}
    </PersonSection>
  );
}

function Past({ c }: { c: Contact }) {
  const past = c.events.filter((e) => eventIsPast(e));
  return past.length ? (
    <>
      <span class="cell-sub">Has done an event with us</span>
      {past.map((ev) => (
        <span class="cell-sub" key={ev.id}>
          <a href={`/events?id=${encodeURIComponent(ev.id)}`}>{ev.name}</a>
          {!ev.startsAt && ev.tentativeFrom && <> · {fmtEventDate(ev)}</>}
        </span>
      ))}
    </>
  ) : (
    <span class="muted">No past events yet</span>
  );
}
