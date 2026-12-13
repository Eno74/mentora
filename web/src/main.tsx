import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App.tsx';
import { moveOldSplit } from './lib/lecture.ts';
import { applyTheme, loadTheme } from './lib/theme.ts';
import './style.css';

// Before the first paint, so a kept theme never flashes the system's.
applyTheme(loadTheme());
moveOldSplit();

const root = document.getElementById('root');
if (root === null) throw new Error('#root is missing from index.html');
createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
