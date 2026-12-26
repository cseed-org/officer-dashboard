import { useRef, useState } from "preact/hooks";
import { PERSON_MARK } from "../../components/PersonDrawer";
import type { CurrentUser } from "../../../lib/contracts";
import { navigate, useSearch } from "../../../lib/nav";
import { recordAt } from "../../../lib/records";
import { MemberProfile, type Notice } from "./MemberProfile";
import { EMPTY, type ListState, MemberDirectory } from "./MemberDirectory";

/** `/members` is the directory with its quick drawer (`?person=`); `/members/<id>` is that person's profile. */
export default function MembersView({ me }: { me: CurrentUser }) {
  useSearch();
  // Kept here, so the way back from a profile finds the list as it was.
  const [list, setList] = useState<ListState>({ filters: EMPTY, offset: 0 });
  /** The member whose Manage tab the profile's "Edit details" opens. */
  const [managing, setManaging] = useState<string | null>(null);
  const linked = useRef<Notice | null>(null);
  const at = recordAt(location.pathname);
  if (at?.route.list === "/members")
    return (
      <MemberProfile
        key={at.id}
        me={me}
        id={at.id}
        linked={linked}
        onEdit={(id) => {
          setManaging(id);
          navigate(`/members?person=${encodeURIComponent(id)}`);
          // Closing the drawer goes back to the profile.
          history.replaceState({ ...(history.state ?? {}), [PERSON_MARK]: true }, "", location.href);
        }}
      />
    );
  return <MemberDirectory me={me} list={list} onList={setList} managing={managing} onManaged={() => setManaging(null)} />;
}
