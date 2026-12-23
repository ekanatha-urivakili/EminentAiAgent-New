import { expect, it } from 'vitest';

// Rules that a review could miss.
const sources = import.meta.glob<string>(['./**/*.{ts,tsx}', '!./**/*.test.*'], { query: '?raw', import: 'default', eager: true });

it('never writes markup or runs text as code', () => {
  expect(Object.keys(sources).length).toBeGreaterThan(15);
  for (const [name, code] of Object.entries(sources)) {
    expect(code, name).not.toMatch(/dangerouslySetInnerHTML|\.(inner|outer)HTML|insertAdjacentHTML|document\.write|\beval\(|new Function\(/);
  }
});
