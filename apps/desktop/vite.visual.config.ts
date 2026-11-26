// Builds the visual fixtures (visual.html) for visual/run.mjs. Never part of the app's production build.
import {defineConfig} from 'vite';
export default defineConfig({base:'./',build:{emptyOutDir:true,minify:false,sourcemap:false,rollupOptions:{input:{visual:'visual.html'}}}});
