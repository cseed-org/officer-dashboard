/** Two forms in one panel (useDrawerForm, src/ui/components/Drawer.tsx): one with unsaved text or not, one saving or not. */
import '../src/styles/app.css';
import { render } from 'preact';
import { useState } from 'preact/hooks';
import { Drawer, useDrawerForm } from '../src/ui/components/Drawer';

function Part({ name }: { name: string }) {
  const [text, setText] = useState('');
  const [saving, setSaving] = useState(false);
  useDrawerForm(text !== '', saving);
  return (
    <form onSubmit={(e) => e.preventDefault()}>
      <input aria-label={name} value={text} onInput={(e) => setText(e.currentTarget.value)} />
      <button type="button" onClick={() => setSaving((s) => !s)}>{saving ? `Finish ${name}` : `Save ${name}`}</button>
    </form>
  );
}
function App() {
  const [open, setOpen] = useState(true);
  const [second, setSecond] = useState(false);
  return (
    <main id="main" tabIndex={-1}>
      <Drawer popup id="host" open={open} title="Record" onClose={() => setOpen(false)}>
        <Part name="First" />
        {second && <Part name="Second" />}
        <button type="button" onClick={() => setSecond((s) => !s)}>Second form</button>
      </Drawer>
    </main>
  );
}
export const mount = () => render(<App />, document.getElementById('fixture')!);
