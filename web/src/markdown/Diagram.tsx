import { memo, useEffect, useState } from 'react';
import { copyText, saveFile } from '../lib/util';
import { Icon } from '../shell/Icon';
import { openPicture, toast } from '../state/app';
import { drawDiagram, drawnBefore } from './draw';

/** A diagram with its text behind a button. The text stays in view while it is written, and when it cannot be drawn. */
export const Diagram = memo(function Diagram({ code, lang, complete }: { code: string; lang: string; complete: boolean }) {
  const [drawing, setDrawing] = useState(() => (complete ? drawnBefore(code) : undefined));
  const [error, setError] = useState('');
  const [asText, setAsText] = useState(false);
  useEffect(() => {
    if (!complete) return;
    let here = true;
    setError('');
    drawDiagram(code).then((d) => { if (here) setDrawing(d); }, (err: Error) => { if (here) { setDrawing(undefined); setError(err.message); } });
    return () => { here = false; };
  }, [code, complete]);
  const picture = drawing && !asText;
  const save = () => void saveFile(new Blob([drawing!.file], { type: 'application/xml' }), 'diagram.drawio').catch(() => toast('Could not save the file.'));
  return (
    <div className="codeblock">
      <div className="codehead"><span>{picture ? 'diagram' : lang}</span><span className="grow" />
        {drawing && <button className="mini-btn" type="button" onClick={() => setAsText(!asText)}>{asText ? 'Show diagram' : 'Show text'}</button>}
        {drawing && <button className="mini-btn" type="button" title="Save as a file that draw.io can open and change" onClick={save}><Icon name="download" size="sm" />draw.io</button>}
        {!picture && <button className="mini-btn" type="button" onClick={async () => { toast(await copyText(code) ? 'Copied' : 'Could not copy'); }}><Icon name="copy" size="sm" />Copy</button>}
      </div>
      {picture ? <button className="diagram" type="button" aria-label="Open diagram" onClick={() => openPicture({ src: drawing.src, alt: 'Diagram' })}><img src={drawing.src} alt="Diagram" /></button>
        : <pre tabIndex={0}><code>{code}</code></pre>}
      {error && <p className="diagram-note" role="status">This diagram could not be drawn: {error}.</p>}
    </div>
  );
});
