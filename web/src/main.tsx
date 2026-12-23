import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './styles.css';
import { registerWorker } from './pwa';
import { App } from './shell/App';
import { trackKeyboard } from './shell/viewport';
import { start } from './state/app';

trackKeyboard();
createRoot(document.getElementById('root')!).render(<StrictMode><App /></StrictMode>);
void start();
registerWorker();
