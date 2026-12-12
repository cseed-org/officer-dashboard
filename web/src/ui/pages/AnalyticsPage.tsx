import AnalyticsView from '../views/AnalyticsView';
import { Gate } from '../shell/Gate';

export default function AnalyticsPage() {
  return <Gate label="analytics">{(me) => <AnalyticsView me={me} />}</Gate>;
}
