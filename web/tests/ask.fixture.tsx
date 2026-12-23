/** The shared question (src/ui/components/ask.tsx) on a page, over a pop-up and over a form with unsaved changes. */
import { render } from 'preact';
import { useState } from 'preact/hooks';
import { type Question, useAsk } from '../src/ui/components/ask';
import { Drawer, useDrawerForm } from '../src/ui/components/Drawer';
import { RowMenu } from '../src/ui/components/people';
import CommandPalette from '../src/ui/shell/CommandPalette';
import '../src/styles/tokens.css';
import '../src/styles/base.css';
import '../src/styles/components.css';
import '../src/styles/tidy.css';

interface Log { answers: boolean[]; runs: number }
declare global { interface Window { log: Log; fail: boolean; finish: () => void } }
interface Props { question?: Partial<Question>; about?: string; slow?: boolean; over?: 'page' | 'popup' | 'form'; removes?: boolean }

function Asks({ question, about, slow, removes }: Props) {
  const ask = useAsk(about);
  const [here, setHere] = useState(true);
  const go = async () => {
    const run = slow
      ? async () => {
          window.log.runs++;
          await new Promise<void>((r) => (window.finish = r));
          if (window.fail) throw new Error('The server said no.');
        }
      : undefined;
    const yes = await ask({ title: 'Delete it?', body: 'First line\nSecond line\n\nAnother paragraph', confirm: 'Delete', danger: true, run, ...question });
    window.log.answers.push(yes);
    if (yes && removes) setHere(false);
  };
  return (
    <>
      {here && <button type="button" onClick={() => void go()}>Ask</button>}
      <RowMenu label="More" items={[{ label: 'Ask from the menu', onSelect: () => void go() }]} />
    </>
  );
}
function Form(props: Props) {
  const { close } = useDrawerForm(true);
  return <form onSubmit={(e) => e.preventDefault()}><input aria-label="Notes" /><Asks {...props} /><button type="button" onClick={close}>Leave</button></form>;
}
function App(props: Props) {
  const [open, setOpen] = useState(true);
  const inside = props.over === 'form' ? <Form {...props} /> : <Asks {...props} />;
  return (
    <main id="main" tabIndex={-1}>
      {props.over && props.over !== 'page' ? <Drawer popup id="host" open={open} title="Record" onClose={() => setOpen(false)}>{inside}</Drawer> : inside}
      <CommandPalette />
    </main>
  );
}
const root = () => document.getElementById('fixture')!;
export const mount = (props: Props) => {
  window.log ??= { answers: [], runs: 0 };
  render(<App {...props} />, root());
};
export const unmount = () => render(null, root());
