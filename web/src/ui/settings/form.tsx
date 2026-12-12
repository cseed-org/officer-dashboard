import { createContext } from 'preact';
import { useContext, useLayoutEffect, useRef } from 'preact/hooks';
import { useUnsavedEdits } from '../../lib/unsaved';

export interface SettingsForm {
  form: () => HTMLFormElement | null;
  busy: boolean;
}
interface Bar {
  set: (key: symbol, form: SettingsForm | null) => void;
}
export const BarContext = createContext<Bar | null>(null);

/**
 * For a form that is also used outside the Settings pop-up (onboarding, organization setup).
 * In the pop-up one bar saves and discards for it, so the form leaves out its own Save button
 * and its "Saved" line (`bar` is true); anywhere else it keeps them. Put `props` on the <form>.
 */
export function useSettingsForm(dirty: boolean, busy: boolean) {
  const bar = useContext(BarContext);
  const ref = useRef<HTMLFormElement>(null);
  const key = useRef<symbol | undefined>(undefined);
  key.current ??= Symbol('settings-form');
  useUnsavedEdits(!!bar && dirty);
  useLayoutEffect(() => bar?.set(key.current!, dirty ? { form: () => ref.current, busy } : null), [bar, dirty, busy]);
  useLayoutEffect(() => () => bar?.set(key.current!, null), [bar]);
  return { bar: !!bar, props: { ref, 'data-settings-form': bar ? '' : undefined } };
}
