/**
 * Under an email field: someone else already has this address. Only a warning, since two people
 * can share one. The link opens them; a form with unsaved changes asks first.
 */
export function EmailInUse({ id, people }: { id: string; people: { id: string; name: string; href: string; as: string }[] }) {
  if (!people.length) return null;
  return (
    <p class="field-hint email-in-use" id={id} role="status">
      {people.map((p, i) => (
        <span key={p.id}>
          {i > 0 && ' '}
          <a href={p.href}>{p.name}</a> already has this as {p.as}.
        </span>
      ))}{' '}
      Two people can share an address, but check it’s the right one.
    </p>
  );
}
