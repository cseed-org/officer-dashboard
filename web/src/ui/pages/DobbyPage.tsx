import { Gate } from '../shell/Gate';
import DobbyView from '../views/dobby/DobbyView';

export default function DobbyPage() {
  return <Gate label="Dobby">{(me) => <DobbyView url={me.dobbyUrl ?? null} />}</Gate>;
}
