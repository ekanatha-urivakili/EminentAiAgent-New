import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';

vi.mock('../state/app', () => ({ openPicture: () => {}, toast: () => {} })); // needs a browser
const { Markdown } = await import('./Markdown');
const { isDiagram } = await import('./draw');
const html = (text: string) => renderToStaticMarkup(<Markdown text={text} />).replace(/^<div class="md">|<\/div>$/g, '');

describe('Markdown', () => {
  it.each([
    ['**a** *b* ~~c~~ `d`', '<p><strong>a</strong> <em>b</em> <del>c</del> <code>d</code></p>'],
    ['# One\ntext', '<h2>One</h2><p>text</p>'],
    ['- a\n  - b\n- c', '<ul><li><p>a</p><ul><li>b</li></ul></li><li>c</li></ul>'],
    ['3. c\n4. d', '<ol start="3"><li>c</li><li>d</li></ol>'],
    ['> quote', '<blockquote><p>quote</p></blockquote>'],
    ['a\n\n---\nb', '<p>a</p><hr/><p>b</p>'],
    ['snake_case_name', '<p>snake_case_name</p>'],
    ['see https://example.com/a.', '<p>see <a href="https://example.com/a" target="_blank" rel="noopener noreferrer">https://example.com/a</a>.</p>'],
  ])('%s', (text, want) => expect(html(text)).toBe(want));

  it('renders tables with alignment', () => {
    expect(html('| a | b |\n|:-:|--:|\n| 1 | 2 |')).toContain('<td class="al-center">1</td><td class="al-right">2</td>');
  });
  it('shows a code block that is still being written', () => {
    expect(html('```go\nfunc main')).toContain('<span class="hl-k">func</span> main');
  });
});

describe('diagrams', () => {
  it.each([
    ['mermaid', 'flowchart TD\n a --> b', true], ['Mermaid', 'pie', true], ['drawio', '<mxfile><diagram/></mxfile>', true], ['xml', '  <mxGraphModel>', true],
    ['xml', '<note/>', false], ['drawio', 'a box', false], ['go', 'mermaid', false], ['', 'flowchart TD', false],
  ])('%s: %s', (lang, code, want) => expect(isDiagram(lang, code)).toBe(want));
  it('stays readable as text until it is drawn', () => {
    expect(html('```mermaid\nflowchart TD\n a["<b>x</b>"] --> b\n```')).toContain('<code>flowchart TD\n a[&quot;&lt;b&gt;x&lt;/b&gt;&quot;] --&gt; b</code>');
  });
});

describe('text of a model or a person cannot become markup', () => {
  it.each([
    '<img src=x onerror=alert(1)>', '<script>alert(1)</script>', '**<b onclick=x>**', '```\n</code><script>x</script>\n```', '| <i> |\n|--|\n| <svg onload=x> |',
  ])('%s', (text) => expect(html(text)).not.toMatch(/<(img|script|b |i>|svg onload)/));

  it.each(['javascript:alert`1`', 'JaVaScRiPt:alert`1`', 'data:text/html,x', '//evil.example', '/\\evil.example', 'vbscript:x'])('link to %s', (href) =>
    expect(html(`[x](${href})`)).toBe('<p><span>x</span></p>'));

  // A picture from another site would tell that site who reads the chat, and when.
  it.each(['https://evil.example/p.png', '//evil.example/p.png', 'data:image/svg+xml;base64,AAAA', '/api/files/1'])('picture from %s', (src) =>
    expect(html(`![alt](${src})`)).toBe('<p>alt</p>'));
  it('shows pictures of this app', () => expect(html('![cat](/api/uploads/1)')).toContain('<img src="/api/uploads/1" alt="cat"'));
});
