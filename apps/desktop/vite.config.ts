import {defineConfig} from 'vitest/config';
export default defineConfig({base:'./',build:{outDir:'../../cmd/tiimi/assets',emptyOutDir:true},test:{environment:'jsdom',include:['src/**/*.test.{ts,tsx}'],globals:false,setupFiles:['src/test-setup.ts']}});
