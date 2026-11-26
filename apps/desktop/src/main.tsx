import {createRoot} from 'react-dom/client';
import {App} from './App';
import {client} from './client';
import './fonts.css';
import '../../../packages/ui/notebook.css';
createRoot(document.getElementById('root')!).render(<App client={client}/>);
