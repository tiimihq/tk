import {afterEach} from 'vitest';
import {cleanup,configure} from '@testing-library/react';
afterEach(()=>cleanup());
import '@testing-library/jest-dom/vitest';
// Waits for the screen (findBy…, waitFor) get 4 s instead of 1 s: under a full parallel run a busy machine can take
// longer than a second to draw a screen, which failed correct tests now and then. A real failure still fails.
configure({asyncUtilTimeout:4000});
