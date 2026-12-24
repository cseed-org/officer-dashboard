import { Gate } from "../shell/Gate";
import BuildspaceView from "../views/buildspace/BuildspaceView";
export default function BuildspacePage() {
  return <Gate label="Buildspace + Launchpad">{(me) => <BuildspaceView me={me} />}</Gate>;
}
