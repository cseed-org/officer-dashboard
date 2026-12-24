import '../src/styles/app.css';
import { render } from 'preact';
import CloudflareWidget from '../src/ui/widgets/cloudflare/CloudflareWidget';

export function mount(size = '2x2', securityEvents = 'unavailable', error = '', empty = false, id = 'traffic-security') {
  document.getElementById('fixture')!.style.cssText = size === '1x1'
    ? 'width:173px;height:136px;display:flex' : 'max-width:640px;height:280px;display:flex';
  const data = empty ? null : id === 'performance' ? { viewer: { accounts: [{ vitals: [{ quantiles: { interactionToNextPaintP75: 150000 } }] }] } } : { securityEvents, viewer: { zones: [{
    // The server sends the groups sorted by name, so firewall comes first.
    ...(securityEvents === 'available' ? { firewallEventsAdaptiveGroups: [{ count: 7 }] } : {}),
    httpRequestsAdaptiveGroups: [{ count: 1200, sum: { edgeResponseBytes: 2500000 } }],
    cached: [{ count: 900 }],
  }] } };
  render(<CloudflareWidget id={id} size={size as any} me={{ permissions: [] } as any}
    overview={{ status: 'loading' } as any} cloudflare={{ status: 'ready', data: { widgets: [{ id, connected: true, lastSync: Date.now(), error, data }] } } as any} />,
    document.getElementById('fixture')!);
}
