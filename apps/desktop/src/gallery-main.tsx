// Separate development entry; never imported by the production bundle.
import {createRoot} from 'react-dom/client';
import {Gallery} from './Gallery';
import './fonts.css';import '../../../packages/ui/notebook.css';
createRoot(document.getElementById('root')!).render(<main><Gallery/></main>);
