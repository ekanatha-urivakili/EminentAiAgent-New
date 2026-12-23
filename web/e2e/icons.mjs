// Draws the icons from icon.svg. Run it in the Playwright image after a change of that file.
import { chromium } from '@playwright/test';
import { readFileSync } from 'node:fs';

const svg = readFileSync('public/icons/icon.svg', 'utf8');
const square = svg.replace(' rx="112"', ''); // iOS and Android cut the corners themselves
const small = square.replace('translate(0 26)', 'translate(51 72) scale(.8)'); // a maskable icon needs a margin
const browser = await chromium.launch();
for (const [name, size, art] of [['icon-192', 192, svg], ['icon-512', 512, svg], ['maskable-512', 512, small], ['apple-touch-icon', 180, square]]) {
  const page = await browser.newPage({ viewport: { width: size, height: size } });
  await page.setContent(`<style>*{margin:0}svg{display:block;width:100vw}</style>${art}`);
  await page.screenshot({ path: `public/icons/${name}.png`, omitBackground: true });
}
await browser.close();
