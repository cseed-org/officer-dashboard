import { safeUrl } from "../../../lib/url";
import type { BuildspaceProject } from "../../../lib/contracts";
import { usePresence } from "../../../lib/live";
import { Notes } from "../../notes/Notes";
import { RichTextView } from "../../richtext/RichTextView";

/** What the team wrote about its project. */
export function ProjectAbout({ project }: { project: BuildspaceProject }) {
  const live = usePresence(`project:${project.id}`, "description", { within: project.cohortId });
  return (
    <section>
      <h3>The project</h3>
      <RichTextView value={project.description} presence={live} empty={<p>No description yet.</p>} />
      {project.links.map((l) => (
        <p>
          <a href={safeUrl(l) ?? undefined} target="_blank" rel="noreferrer">
            {l}
          </a>
        </p>
      ))}
    </section>
  );
}

/** Officers' notes on a project. The portal never gets them. */
export function ProjectNotes({ id, locked }: { id: string; locked: boolean }) {
  const live = usePresence(`project:${id}`, "notes");
  return <Notes of="project" id={id} presence={live} locked={locked} heading="h3" />;
}
