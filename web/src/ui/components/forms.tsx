import type { RefObject } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState, type Dispatch, type StateUpdater } from 'preact/hooks';
import { ATTACHMENT_MAX_BYTES, ATTACHMENT_MIME_TYPES } from '../../core/constants';
import { isStorageUnavailable } from '../../lib/api/client';
import { bytes } from '../../lib/format';
import { DrawerBody } from './Drawer';
import { Icon } from './Icon';
import type { describe } from './kit';
import { ErrorState, Loading } from './states';

export const Waiting = ({ label }: { label: string }) => (
  <DrawerBody>
    <Loading rows={8} label={label} />
  </DrawerBody>
);
export const LoadFailed = (props: { error: unknown; onRetry: () => void }) => (
  <DrawerBody>
    <ErrorState {...props} />
  </DrawerBody>
);

/** After a refused save (`refuse`) the first field with a mistake takes the focus (its section opens). */
export function useFirstMistake() {
  const form = useRef<HTMLFormElement>(null);
  const [refused, setRefused] = useState(0);
  useEffect(() => {
    if (!refused) return;
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()));
    return () => cancelAnimationFrame(frame);
  }, [refused]);
  return { form, refuse: () => setRefused((n) => n + 1) };
}

/**
 * A form that can't be changed while it is sent: its success clears it, and would drop what was typed
 * meanwhile. Put `form` and `inert={busy}` on the form. The focus comes back when it opens again.
 * A form that already has a ref (`useFirstMistake`) passes it as `given`. `held`: its Drawer is held
 * open meanwhile (`useDrawerForm`), which puts the focus on the title: it comes back from there too.
 */
export function useSending(given?: RefObject<HTMLFormElement | null>, held = false) {
  const own = useRef<HTMLFormElement>(null);
  const form = given ?? own;
  const [busy, setBusy] = useState(false);
  const from = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (busy) return;
    const active = document.activeElement;
    if (active === document.body || (held && active === form.current?.closest('dialog')?.querySelector('[tabindex="-1"]'))) from.current?.focus();
    from.current = null;
  }, [busy, held, form]);
  const send = async (write: () => Promise<void>) => {
    const active = document.activeElement as HTMLElement | null;
    from.current = form.current?.contains(active) ? active : null;
    setBusy(true);
    try {
      await write();
    } finally {
      setBusy(false);
    }
  };
  return { form, busy, send };
}

/** The files picked in a request form. What is wrong with a pick goes to `errors.files`. */
export function useFilePicks(tooMany: string, setErrors: Dispatch<StateUpdater<Record<string, string>>>) {
  const [files, setFiles] = useState<File[]>([]);
  const addFiles = (list: FileList | null) => {
    if (!list) return;
    const next = [...files];
    const problems: string[] = [];
    for (const file of Array.from(list)) {
      if (!(ATTACHMENT_MIME_TYPES as readonly string[]).includes(file.type)) problems.push(`${file.name}: use PDF, PNG, JPEG, WebP or HEIC`);
      else if (file.size > ATTACHMENT_MAX_BYTES) problems.push(`${file.name} is ${bytes(file.size)}; the limit is ${bytes(ATTACHMENT_MAX_BYTES)}`);
      else if (next.length >= 10) problems.push(tooMany);
      else if (!next.some((x) => x.name === file.name && x.size === file.size)) next.push(file);
    }
    setFiles(next);
    setErrors((e) => {
      const { files: _drop, ...rest } = e;
      return problems.length ? { ...rest, files: problems.join('. ') + '.' } : rest;
    });
  };
  return { files, setFiles, addFiles };
}

export const FileInput = ({ onFiles, ...props }: ReturnType<typeof describe> & { onFiles: (list: FileList | null) => void }) => (
  <input
    type="file"
    multiple
    accept={ATTACHMENT_MIME_TYPES.join(',')}
    {...props}
    onChange={(e) => {
      onFiles(e.currentTarget.files);
      e.currentTarget.value = '';
    }}
  />
);

export function PickedFiles({ files, setFiles, class: cls, icon }: { files: File[]; setFiles: (files: File[]) => void; class: string; icon?: boolean }) {
  if (!files.length) return null;
  return (
    <ul class={cls} aria-label="Files to upload">
      {files.map((file, i) => (
        <li key={`${file.name}-${file.size}`}>
          {icon && <Icon name="file" size={14} />}
          <span class="file-name">{file.name}</span>
          <span class="file-meta">{bytes(file.size)}</span>
          <button type="button" class="linkish linkish--danger" onClick={() => setFiles(files.filter((_, j) => j !== i))} aria-label={`Remove ${file.name}`}>
            Remove
          </button>
        </li>
      ))}
    </ul>
  );
}

/** Uploads one file after the other. A failed one doesn't stop the rest, unless there is no file storage: they would all fail. */
export async function uploadFiles(files: File[], kind: string, setBusy: (text: string) => void, send: (body: FormData) => Promise<unknown>) {
  let uploadFailed = 0;
  for (const [i, file] of files.entries()) {
    setBusy(`Uploading ${i + 1} of ${files.length}…`);
    const body = new FormData();
    body.set('kind', kind);
    body.set('file', file);
    try {
      await send(body);
    } catch (err) {
      if (isStorageUnavailable(err)) return { uploadFailed: uploadFailed + files.length - i, storageOff: true };
      uploadFailed++;
    }
  }
  return { uploadFailed, storageOff: false };
}
