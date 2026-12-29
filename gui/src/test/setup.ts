import '@testing-library/jest-dom/vitest';
import { afterEach, beforeEach } from 'vitest';
import { cleanup } from '@testing-library/svelte';
import { setLanguage } from '../lib/i18n/index.svelte';

// not in jsdom
Element.prototype.scrollIntoView ??= () => {};
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };

// every test starts in English, so tests can compare with t('…')
beforeEach(() => setLanguage('en', ''));
afterEach(() => cleanup());
