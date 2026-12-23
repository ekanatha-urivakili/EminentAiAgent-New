import { Fragment, memo, useState, type ReactNode } from 'react';
import { copyText } from '../lib/util';
import { Icon } from '../shell/Icon';
import { openPicture } from '../state/app';
import { isDiagram } from './draw';
import { Diagram } from './Diagram';

// Model and user text becomes React elements only. There is no HTML step, so markup in it stays text.
const FENCE = /^ {0,3}(`{3,}|~{3,})\s*([\w+#.-]*)\s*$/;
const HEADING = /^ {0,3}(#{1,6})\s+(.+?)\s*$/;
const RULE = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/;
const QUOTE = /^ {0,3}>/;
const ITEM = /^( *)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const TABLE = /^ *\|? *:?-+:? *(\| *:?-+:? *)*\|? *$/;
const INLINE = [
  '(`+)([\\s\\S]+?)\\1',
  '!\\[([^\\]\\n]*)\\]\\(([^()\\s]+)\\)',
  '\\[([^\\]\\n]+)\\]\\(([^()\\s]+)\\)',
  '\\*\\*(?=\\S)([\\s\\S]*?\\S)\\*\\*',
  '__(?=\\S)([\\s\\S]*?\\S)__',
  '~~(?=\\S)([\\s\\S]*?\\S)~~',
  '\\*(?=\\S)([^*\\n]*?\\S)\\*',
  '(?<![A-Za-z0-9])_(?=\\S)([^_\\n]*?\\S)_(?![A-Za-z0-9])',
  '(https?:\\/\\/[^\\s<>()]*[^\\s<>()*_.,;:!?\'"])',
].join('|');

// "\" counts as "/" for browsers, so /\host would leave this site like //host does.
const allowedHref = (u: string) => /^(https?:\/\/|mailto:)/i.test(u) || /^\/(?![/\\])/.test(u);
const allowedImage = (u: string) => /^\/api\/(uploads|shared)\//.test(u) || /^data:image\/(png|jpeg|webp|gif);base64,[A-Za-z0-9+/=]+$/.test(u);
export const isVideo = (u: string) => u.endsWith('?type=video');

function plain(text: string): ReactNode[] {
  return text.split('\n').map((part, i) => <Fragment key={i}>{i > 0 && <br />}{part}</Fragment>);
}

function inline(text: string): ReactNode[] {
  const re = new RegExp(INLINE, 'g');
  const out: ReactNode[] = [];
  let last = 0;
  const add = (node: ReactNode) => out.push(<Fragment key={out.length}>{node}</Fragment>);
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > last) add(plain(text.slice(last, m.index)));
    last = re.lastIndex;
    const strong = m[7] ?? m[8];
    const em = m[10] ?? m[11];
    if (m[1] !== undefined) add(<code>{m[2]}</code>);
    else if (m[4] !== undefined) add(picture(m[4], m[3] ?? ''));
    else if (m[6] !== undefined) add(link(m[6], inline(m[5] ?? '')));
    else if (strong !== undefined) add(<strong>{inline(strong)}</strong>);
    else if (m[9] !== undefined) add(<del>{inline(m[9])}</del>);
    else if (em !== undefined) add(<em>{inline(em)}</em>);
    else if (m[12] !== undefined) add(link(m[12], m[12]));
  }
  if (last < text.length) add(plain(text.slice(last)));
  return out;
}

function picture(src: string, alt: string): ReactNode {
  if (!allowedImage(src)) return alt || 'image';
  if (isVideo(src)) return <video src={src} controls playsInline loop preload="metadata" aria-label={alt} />;
  return <button className="md-pic" type="button" aria-label={'Open picture: ' + (alt || 'untitled')} onClick={() => openPicture({ src, alt })}><img src={src} alt={alt} loading="lazy" /></button>;
}

function link(href: string, label: ReactNode): ReactNode {
  return allowedHref(href) ? <a href={href} target="_blank" rel="noopener noreferrer">{label}</a> : <span>{label}</span>;
}

const KEYWORDS = new Set(('abstract and as async await bool boolean break byte case catch chan char class const continue def default defer del delete do double elif else end enum '
  + 'error except export extends false final finally float fn for from func function global go goto if impl implements import in instanceof int interface is lambda let long map match mod mut new nil none not null '
  + 'or package pass private protected pub public raise range return select self static str string struct super switch then this throw throws true try type typeof union use var void where while with yield '
  + 'insert into values update set create table alter drop join on group by order limit primary key references').split(' '));
const HASH_COMMENTS = /^(py|python|sh|bash|zsh|shell|console|ya?ml|toml|rb|ruby|r|dockerfile|makefile|make|perl|conf|ini|env)$/i;
const NO_COLORS = /^(|text|txt|plain|plaintext|md|markdown|diff|log|output|mermaid)$/i;

function highlight(code: string, lang: string): ReactNode {
  if (NO_COLORS.test(lang) || code.length > 40000) return code;
  const comments = HASH_COMMENTS.test(lang) ? '#[^\\n]*' : /^(sql|lua|haskell|hs)$/i.test(lang) ? '--[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/' : '\\/\\/[^\\n]*|\\/\\*[\\s\\S]*?(?:\\*\\/|$)|<!--[\\s\\S]*?-->';
  const re = new RegExp('(' + comments + ')|("(?:\\\\.|[^"\\\\\\n])*"|\'(?:\\\\.|[^\'\\\\\\n])*\'|`(?:\\\\.|[^`\\\\])*`)|(\\b\\d[\\w.]*\\b)|([A-Za-z_]\\w*)', 'g');
  const out: ReactNode[] = [];
  let last = 0;
  for (let m = re.exec(code); m; m = re.exec(code)) {
    const word = m[4] ?? '';
    const cls = m[1] ? 'hl-c' : m[2] ? 'hl-s' : m[3] ? 'hl-n' : KEYWORDS.has(word) || (/^sql$/i.test(lang) && KEYWORDS.has(word.toLowerCase())) ? 'hl-k' : '';
    if (!cls) continue;
    out.push(code.slice(last, m.index), <span key={m.index} className={cls}>{m[0]}</span>);
    last = re.lastIndex;
  }
  out.push(code.slice(last));
  return out;
}

const CodeBlock = memo(function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => { if (await copyText(code)) { setCopied(true); setTimeout(() => setCopied(false), 1400); } };
  return (
    <div className="codeblock">
      <div className="codehead"><span>{lang || 'text'}</span><button className="mini-btn" type="button" onClick={copy}><Icon name={copied ? 'check' : 'copy'} size="sm" />{copied ? 'Copied' : 'Copy'}</button></div>
      <pre tabIndex={0}><code>{highlight(code, lang)}</code></pre>
    </div>
  );
});

const startsBlock = (l: string) => FENCE.test(l) || HEADING.test(l) || RULE.test(l) || QUOTE.test(l) || ITEM.test(l);
const indentOf = (l: string) => l.length - l.trimStart().length;
const cells = (line: string) => line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());

function table(lines: string[], at: number): [ReactNode, number] {
  const aligns = cells(lines[at + 1]!).map((c) => (c.startsWith(':') && c.endsWith(':') ? 'al-center' : c.endsWith(':') ? 'al-right' : 'al-left'));
  const rows: string[][] = [];
  let i = at + 2;
  while (i < lines.length && lines[i]!.includes('|') && lines[i]!.trim()) rows.push(cells(lines[i++]!));
  return [(
    <div className="tbl" tabIndex={0}><table>
      <thead><tr>{cells(lines[at]!).map((c, k) => <th key={k} className={aligns[k]}>{inline(c)}</th>)}</tr></thead>
      <tbody>{rows.map((row, r) => <tr key={r}>{row.map((c, k) => <td key={k} className={aligns[k]}>{inline(c)}</td>)}</tr>)}</tbody>
    </table></div>
  ), i];
}

function list(lines: string[], at: number): [ReactNode, number] {
  const first = ITEM.exec(lines[at]!)!;
  const indent = first[1]!.length;
  const ordered = /\d/.test(first[2]!);
  const items: ReactNode[] = [];
  let i = at;
  while (i < lines.length) {
    const m = ITEM.exec(lines[i]!);
    if (!m || m[1]!.length !== indent || /\d/.test(m[2]!) !== ordered) break;
    const body = [m[3]!];
    const inner = indent + m[2]!.length + 1;
    for (i++; i < lines.length; i++) {
      const next = lines[i]!;
      if (!next.trim()) {
        if (i + 1 < lines.length && indentOf(lines[i + 1]!) > indent) { body.push(''); continue; }
        break;
      }
      if (indentOf(next) <= indent) break;
      body.push(next.slice(Math.min(inner, indentOf(next))));
    }
    items.push(<li key={items.length}>{body.slice(1).some(startsBlock) ? blocks(body.join('\n')) : inline(body.join('\n'))}</li>);
  }
  // The number that the text starts with, so that a list goes on after a code block.
  return [ordered ? <ol start={Number.parseInt(first[2]!, 10)}>{items}</ol> : <ul>{items}</ul>, i];
}

function blocks(source: string): ReactNode[] {
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  const out: ReactNode[] = [];
  const add = (node: ReactNode) => out.push(<Fragment key={out.length}>{node}</Fragment>);
  let para: string[] = [];
  const flush = () => { if (para.length) add(<p>{inline(para.join('\n'))}</p>); para = []; };
  let i = 0;
  while (i < lines.length) {
    const line = lines[i]!;
    const fence = FENCE.exec(line);
    if (fence) {
      flush();
      const close = new RegExp('^ {0,3}' + fence[1]![0] + '{' + fence[1]!.length + ',}\\s*$');
      const body: string[] = [];
      for (i++; i < lines.length && !close.test(lines[i]!); i++) body.push(lines[i]!);
      const complete = i++ < lines.length; // a reply that is still being written has no end mark yet
      const code = body.join('\n');
      const lang = fence[2]!;
      add(isDiagram(lang, code) ? <Diagram code={code} lang={lang} complete={complete} /> : <CodeBlock code={code} lang={lang} />);
      continue;
    }
    const heading = HEADING.exec(line);
    if (!line.trim()) { flush(); i++; }
    else if (heading) {
      flush(); i++;
      const Tag = ('h' + Math.min(heading[1]!.length + 1, 6)) as 'h2';
      add(<Tag>{inline(heading[2]!.replace(/\s+#+$/, ''))}</Tag>);
    } else if (RULE.test(line)) { flush(); i++; add(<hr />); }
    else if (QUOTE.test(line)) {
      flush();
      const body: string[] = [];
      for (; i < lines.length && QUOTE.test(lines[i]!); i++) body.push(lines[i]!.replace(/^ {0,3}> ?/, ''));
      add(<blockquote>{blocks(body.join('\n'))}</blockquote>);
    } else if (line.includes('|') && TABLE.test(lines[i + 1] ?? '')) { flush(); const [node, next] = table(lines, i); add(node); i = next; }
    else if (ITEM.test(line)) { flush(); const [node, next] = list(lines, i); add(node); i = next; }
    else { para.push(line); i++; }
  }
  flush();
  return out;
}

export const Markdown = memo(function Markdown({ text }: { text: string }) {
  return <div className="md">{blocks(text)}</div>;
});
