// Entry of visual.html, the visual and accessibility fixtures (B022). Development only: not in the production build.
// visual.html?scenario=dense&theme=midnight#/issues draws the real App over a scripted workspace.
import './clock';
import {createRoot} from 'react-dom/client';
import {App} from '../App';
import {pending,scenarioClient,SCENARIOS,THEMES,type Scenario,type ThemeName} from './scenarios';
import '../fonts.css';import '../../../../packages/ui/notebook.css';

const q=new URLSearchParams(location.search);
const scenario=(SCENARIOS as readonly string[]).includes(q.get('scenario')??'')?q.get('scenario') as Scenario:'sample';
const theme=(THEMES as readonly string[]).includes(q.get('theme')??'')?q.get('theme') as ThemeName:'notebook';
// The runner asks this whether the screen has settled: no call waiting, for a moment, with fonts loaded.
(window as unknown as {__visual:unknown}).__visual={scenario,theme,settled:(quietMs:number)=>pending.count===0&&performance.now()-pending.settledAt>=quietMs&&document.fonts.status==='loaded'};
createRoot(document.getElementById('root')!).render(<App client={scenarioClient(scenario,theme)} fixture/>);
