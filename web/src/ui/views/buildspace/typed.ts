/**
 * "Leave without saving?" for the project, builder and program forms. They are read when they are
 * saved, so what was typed is told from the form itself: it is compared with how it opened, and
 * with what was saved once it has been.
 *
 * A field that holds its value in state has to take it on `input`: the check below renders the form
 * before `change` comes, which would put the old value back.
 */
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { useDrawerForm } from "../../components/Drawer";

const read = (form: HTMLFormElement) => JSON.stringify([...new FormData(form)]);

export function useTyped(saving: boolean) {
  const form = useRef<HTMLFormElement>(null);
  const kept = useRef("");
  const [typed, setTyped] = useState(false);
  useLayoutEffect(() => {
    const el = form.current!;
    kept.current = read(el);
    const check = () => setTyped(read(el) !== kept.current);
    el.addEventListener("input", check);
    el.addEventListener("change", check);
    // Rich text and the member picker write to a hidden field, which sends no event.
    const hidden = new MutationObserver(check);
    hidden.observe(el, { subtree: true, attributes: true, attributeFilter: ["value"] });
    return () => {
      el.removeEventListener("input", check);
      el.removeEventListener("change", check);
      hidden.disconnect();
    };
  }, []);
  const { close, leave } = useDrawerForm(typed, saving);
  const saved = () => {
    if (form.current) kept.current = read(form.current);
    setTyped(false);
  };
  return { form, close, leave, saved };
}
