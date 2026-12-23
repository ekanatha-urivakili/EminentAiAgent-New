import { type ReactNode } from 'react';
import { Icon } from '../shell/Icon';
import { navigate } from '../state/app';

/** A page behind More, with the way back. */
export function SubPage({ title, note, action, back = '/app/more', backTo = 'More', children }: { title: string; note?: string; action?: ReactNode; back?: string; backTo?: string; children: ReactNode }) {
  return (
    <div className="page page-wide" data-scroller="1">
      <button className="link-btn back-link" type="button" onClick={() => navigate(back)}><Icon name="arrow-left" size="sm" />{backTo}</button>
      <div className="page-head-row"><div><h1>{title}</h1>{note && <p className="muted">{note}</p>}</div>{action}</div>
      {children}
    </div>
  );
}

export function Failure({ text, retry }: { text: string; retry?(): void }) {
  return <div className="callout danger" role="alert"><div className="stack-sm"><p>{text}</p>{retry && <div><button className="btn sm" type="button" onClick={retry}>Try again</button></div>}</div></div>;
}

export function Switch({ label, hint, on, disabled, change }: { label: string; hint?: string; on: boolean; disabled?: boolean; change(on: boolean): void }) {
  return (
    <label className="cell"><span className="cell-main"><b>{label}</b>{hint && <small>{hint}</small>}</span>
      <input className="toggle" type="checkbox" role="switch" aria-label={label} checked={on} disabled={disabled} onChange={(e) => change(e.target.checked)} /></label>
  );
}

export function Pick({ label, hint, value, options, change }: { label: string; hint?: string; value: string; options: readonly (readonly [string, string])[]; change(value: string): void }) {
  return (
    <label className="cell"><span className="cell-main"><b>{label}</b>{hint && <small>{hint}</small>}</span>
      <select className="access" aria-label={label} value={value} onChange={(e) => change(e.target.value)}>{options.map(([id, name]) => <option key={id} value={id}>{name}</option>)}</select></label>
  );
}
