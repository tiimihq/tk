// Separate development entry; never imported by the production bundle.
import {createRoot} from 'react-dom/client';
import {App} from './App';
import {fixtureClient} from './fixture-client';
import './fonts.css';import '../../../packages/ui/notebook.css';
createRoot(document.getElementById('root')!).render(<App client={fixtureClient} fixture/>);
