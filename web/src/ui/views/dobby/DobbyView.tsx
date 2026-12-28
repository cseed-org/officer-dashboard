import { Icon } from '../../components/Icon';
import { PageActions } from '../../components/kit';
import { Empty } from '../../components/states';
import { DobbyFrame } from './DobbyFrame';

export default function DobbyView({ url }: { url: string | null }) {
  if (!url) return <Empty title="Dobby has no page here">This dashboard isn't connected to Dobby's page. Whoever runs the server can set its address.</Empty>;
  return (
    <>
      <PageActions>
        <a class="btn" href={url} target="_blank" rel="noopener noreferrer">
          <Icon name="external" size={16} />
          Open in a new tab
        </a>
      </PageActions>
      <DobbyFrame src={`${url}/`} />
    </>
  );
}
