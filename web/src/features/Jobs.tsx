import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { api, messageOf } from '../api/client';
import type { JobResult, JobRun, Jobs as State, JobSearch } from '../api/types';
import { readAsDataURL, saveFile, shortDate } from '../lib/util';
import { Icon } from '../shell/Icon';
import { ask, toast } from '../state/app';
import { Failure, SubPage, Switch } from './parts';

const TYPES = [['permanent', 'Permanent'], ['contract', 'Contract'], ['temporary', 'Temporary'], ['part-time', 'Part-time']] as const;
const MODES = [['remote', 'Remote'], ['hybrid', 'Hybrid'], ['office', 'Office']] as const;
const ZONES = Intl.supportedValuesOf?.('timeZone') ?? [];
const HERE = Intl.DateTimeFormat().resolvedOptions().timeZone;
const money = (n: number) => '£' + n.toLocaleString('en-GB');
const span = (low = 0, high = 0, per: string) => (low && high > low ? `${money(low)} to ${money(high)} ${per}` : low || high ? `${money(Math.max(low, high))} ${per}` : '');
const SOURCES: Record<string, string> = { reed: 'Reed', import: 'Your imported jobs' };

export function Jobs() {
  const [state, setState] = useState<State | null>(null);
  const [error, setError] = useState('');
  const [view, setView] = useState<'results' | 'search' | null>(null);
  const [chosen, setChosen] = useState('');
  const [busy, setBusy] = useState(false);
  const load = useCallback(() => api<State>('/api/jobs').then((s) => {
    setState(s);
    setError('');
    setView((v) => v ?? (s.runs.length ? 'results' : 'search')); // only once: a form that is being filled in stays open
  }, (err) => setError(messageOf(err))), []);
  useEffect(() => { void load(); }, [load]);
  const search = async () => {
    setBusy(true);
    try { const run = await api<JobRun>('/api/jobs/runs', 'POST', {}); await load(); setChosen(run.id); setView('results'); }
    catch (err) { toast(messageOf(err)); }
    setBusy(false);
  };
  const run = state?.runs.find((r) => r.id === chosen) ?? state?.runs.find((r) => r.status !== 'skipped') ?? state?.runs[0];
  return (
    <SubPage title="Jobs" note={state?.next_run ? `The next search is on ${new Date(state.next_run).toLocaleString([], { weekday: 'long', hour: '2-digit', minute: '2-digit' })}.` : 'Finds jobs by your rules. No model takes part, and it never applies for you.'}
      action={<button className="btn sm primary" type="button" disabled={busy || !state} onClick={() => void search()}><Icon name="search" size="sm" />{busy ? 'Searching…' : 'Search now'}</button>}>
      {error && <Failure text={error} retry={() => void load()} />}
      {!state && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {state && <>
        <div className="group"><div className="segments" role="radiogroup" aria-label="Part of the page">
          {([['results', 'Results'], ['search', 'Your search']] as const).map(([id, label]) => <label key={id}><input type="radio" name="jobs-view" checked={view === id} onChange={() => setView(id)} /><span>{label}</span></label>)}
        </div></div>
        {view === 'search' ? <Setup state={state} changed={load} /> : run ? <Results key={run.id + run.status} runs={state.runs} run={run} choose={setChosen} /> : <div className="card"><p className="muted">No search yet. Fill in “Your search”, then press “Search now”.</p></div>}
      </>}
    </SubPage>
  );
}

const nameOf = (r: JobRun) => `${shortDate(r.started_at)}${r.status === 'skipped' ? ', not run' : r.status === 'failed' ? ', failed' : `, ${r.recommended} recommended`}`;

function Results({ runs, run, choose }: { runs: JobRun[]; run: JobRun; choose(id: string): void }) {
  const [results, setResults] = useState<JobResult[] | null>(null);
  const [error, setError] = useState('');
  const load = useCallback(() => api<{ results: JobResult[] }>('/api/jobs/runs/' + run.id).then((r) => { setResults(r.results); setError(''); }, (err) => setError(messageOf(err))), [run.id]);
  useEffect(() => { void load(); }, [load]);
  const mark = async (job: JobResult, state: string) => {
    try {
      await api('/api/jobs/listings/' + job.id, 'PATCH', { state });
      setResults((all) => all && all.map((j) => (j.id === job.id ? { ...j, state } : j)));
    } catch (err) { toast(messageOf(err)); }
  };
  const report = async () => {
    try {
      const answer = await fetch(`/api/jobs/runs/${run.id}/report`);
      if (!answer.ok) throw new Error('the report could not be read');
      await saveFile(new Blob([await answer.text()], { type: 'text/markdown' }), `jobs-${run.started_at.slice(0, 10)}.md`);
    } catch (err) { toast(messageOf(err)); }
  };
  const visible = results?.filter((j) => j.state !== 'hidden');
  const left = Object.entries(run.rejected).sort((a, b) => b[1] - a[1]);
  return (
    <>
      <div className="row jobs-bar">
        <select className="input" aria-label="Which search" value={run.id} onChange={(e) => choose(e.target.value)}>{runs.map((r) => <option key={r.id} value={r.id}>{nameOf(r)}</option>)}</select>
        <button className="btn" type="button" disabled={!results?.length} onClick={() => void report()}><Icon name="download" size="sm" />Report</button>
      </div>
      {run.sources.filter((s) => s.status === 'failed').map((s) => <Failure key={s.source} text={`${SOURCES[s.source] ?? s.source}: ${s.note}.`} />)}
      {run.status === 'skipped' && <div className="callout"><p>The machine was off or asleep at this time, and for more than 12 hours after it.</p></div>}
      {run.status !== 'skipped' && <p className="muted small">
        {run.sources.map((s) => `${SOURCES[s.source] ?? s.source}: ${s.status === 'off' ? 'off' : `${s.found} found`}`).join(' · ')} · {run.matched} fit
        {run.mail === 'sent' && ' · sent by mail'}{run.mail === 'failed' && ' · the mail could not be sent'}
      </p>}
      {error && <Failure text={error} retry={() => void load()} />}
      {!results && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {visible?.length === 0 && run.status === 'done' && <div className="card"><p className="muted">Nothing fits. Fewer rules under “Your search” let more jobs through.</p></div>}
      {!!visible?.length && <ul className="jobs">{visible.map((j) => <Job key={j.id} job={j} mark={(state) => void mark(j, state)} />)}</ul>}
      {left.length > 0 && <details className="group"><summary className="cell"><span className="cell-main"><b>Left out: {left.reduce((n, [, c]) => n + c, 0)}</b></span><Icon name="chevron" size="sm" /></summary>
        {left.map(([why, count]) => <div key={why} className="cell"><span className="cell-main">{why[0]!.toUpperCase() + why.slice(1)}</span>{count}</div>)}</details>}
    </>
  );
}

function Job({ job, mark }: { job: JobResult; mark(state: string): void }) {
  const p = job.posting;
  const facts = [p.location, span(p.salary_min, p.salary_max, 'a year') || span(p.day_rate_min, p.day_rate_max, 'a day'), p.work_mode, p.employment_type, p.posted && shortDate(p.posted)].filter(Boolean);
  return (
    <li className="card stack-sm">
      <div className="job-head"><div>{p.url ? <a className="card-title" href={p.url} target="_blank" rel="noopener noreferrer">{p.title}</a> : <b className="card-title">{p.title}</b>}<div>{p.company}</div></div>
        <span className="job-score" title="Points out of 100">{job.score}</span></div>
      <p className="muted small">{facts.join(' · ')}</p>
      <div className="chips">{job.recommended && <span className="chip good">Recommended</span>}{job.is_new && <span className="chip">New</span>}{job.reasons.map((r) => <span key={r} className="chip">{r}</span>)}{job.risks.map((r) => <span key={r} className="chip warn">{r}</span>)}</div>
      {p.description && <details><summary>Description</summary><p className="lines small">{p.description}</p></details>}
      <div className="chips">
        {([['saved', 'Save', 'Saved'], ['applied', 'I applied', 'Applied']] as const).map(([state, label, done]) => (
          <button key={state} className={'btn sm' + (job.state === state ? ' primary' : '')} type="button" aria-pressed={job.state === state} onClick={() => mark(job.state === state ? 'new' : state)}>{job.state === state ? done : label}</button>))}
        <button className="btn sm" type="button" onClick={() => mark('hidden')}>Hide</button>
      </div>
    </li>
  );
}

const words = (text: string) => text.split(',').map((w) => w.trim()).filter(Boolean);

function Setup({ state, changed }: { state: State; changed(): Promise<unknown> }) {
  const [s, setS] = useState<JobSearch>(state.search);
  const [lists, setLists] = useState({ titles: s.titles.join(', '), skills: s.skills.join(', '), excluded: s.excluded.join(', ') });
  const [schedule, setSchedule] = useState(state.schedule);
  const [mail, setMail] = useState(state.mail_digest);
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const cv = useRef<HTMLInputElement>(null);
  const jobs = useRef<HTMLInputElement>(null);
  const run = async (fn: () => Promise<string | void>) => {
    if (busy) return;
    setBusy(true);
    try { const said = await fn(); await changed(); if (said) toast(said); } catch (err) { toast(messageOf(err)); }
    setBusy(false);
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api('/api/jobs/settings', 'PUT', { search: { ...s, titles: words(lists.titles), skills: words(lists.skills), excluded: words(lists.excluded) }, schedule, mail_digest: mail });
      await changed();
      toast('Saved');
    } catch (err) { setError(messageOf(err)); }
    setBusy(false);
  };
  const list = (name: keyof typeof lists, label: string, hint: string) => <label className="field">{label}<input className="input" value={lists[name]} placeholder={hint} onChange={(e) => setLists({ ...lists, [name]: e.target.value })} /></label>;
  const number = (name: 'radius_miles' | 'posted_within_days' | 'min_salary' | 'min_day_rate' | 'min_contract_months', label: string, empty = true) => (
    <label className="field">{label}<input className="input" type="number" inputMode="numeric" min={0} value={empty && !s[name] ? '' : s[name]} placeholder="Any" onChange={(e) => setS({ ...s, [name]: Math.max(0, Math.round(Number(e.target.value))) })} /></label>
  );
  const boxes = (name: 'employment_types' | 'work_modes', label: string, options: readonly (readonly [string, string])[]) => (
    <fieldset className="field boxes"><legend>{label}</legend>{options.map(([id, text]) => (
      <label key={id}><input type="checkbox" checked={s[name].includes(id)} onChange={(e) => setS({ ...s, [name]: e.target.checked ? [...s[name], id] : s[name].filter((v) => v !== id) })} />{text}</label>
    ))}<small className="muted">None means that any is fine.</small></fieldset>
  );
  return (
    <>
      <form className="stack jobs-form" onSubmit={save}>
        <h2>What you look for</h2>
        {list('titles', 'Job titles, with commas between', 'Go engineer, Platform engineer')}
        {list('skills', 'Skills', 'Go, Kubernetes, PostgreSQL')}
        {list('excluded', 'Words that rule a job out', 'gambling, unpaid')}
        <div className="pair"><label className="field">Place<input className="input" value={s.location} placeholder="Anywhere" maxLength={100} onChange={(e) => setS({ ...s, location: e.target.value })} /></label>{number('radius_miles', 'Miles around it', false)}</div>
        <div className="pair">{number('min_salary', 'Lowest salary, £ a year')}{number('min_day_rate', 'Lowest day rate, £')}</div>
        <div className="pair">{number('min_contract_months', 'Shortest contract, months')}{number('posted_within_days', 'Days since it was posted', false)}</div>
        {boxes('employment_types', 'Employment', TYPES)}
        {boxes('work_modes', 'Where you work', MODES)}
        <h2>Every day</h2>
        <div className="group">
          <Switch label="Search every day" hint="Also after the Mac was asleep, up to 12 hours late. New jobs that fit are noted in Dot." on={schedule.enabled}
            change={(enabled) => setSchedule({ ...schedule, enabled, time_zone: enabled && !state.schedule.enabled && HERE ? HERE : schedule.time_zone })} />
          {schedule.enabled && <>
            <label className="cell"><span className="cell-main"><b>Time</b></span><input className="access" type="time" required value={schedule.time} onChange={(e) => setSchedule({ ...schedule, time: e.target.value })} /></label>
            <label className="cell"><span className="cell-main"><b>Time zone</b></span><select className="access" value={schedule.time_zone} onChange={(e) => setSchedule({ ...schedule, time_zone: e.target.value })}>
              {[...new Set([schedule.time_zone, ...ZONES])].map((z) => <option key={z}>{z}</option>)}</select></label>
            {state.can_mail && <Switch label="Also by mail" hint="To the address of your account, and only when there is something new" on={mail} change={setMail} />}
          </>}
        </div>
        {error && <p className="error" role="alert">{error}</p>}
        <div><button className="btn primary" type="submit" disabled={busy}>Save</button></div>
      </form>
      <h2>Where it looks</h2>
      <div className="group">
        <div className="cell job-source"><Icon name="search" /><span className="cell-main"><b>Reed</b><small>{state.has_key ? 'Your key is stored, encrypted.' : state.can_keep_key ? <>Needs a free key from <a href="https://www.reed.co.uk/developers/jobseeker" target="_blank" rel="noopener noreferrer">reed.co.uk/developers</a>. Your job titles, skills and place are sent to Reed.</> : 'Needs secrets/data_key, which encrypts the key: run host/install.sh.'}</small></span>
          {state.has_key ? <button className="btn sm" type="button" disabled={busy} onClick={() => ask({ title: 'Remove the key?', text: 'Reed is not searched any more. Jobs that were found stay.', ok: 'Remove', danger: true, run: async () => { await api('/api/jobs/reed-key', 'DELETE'); await changed(); } })}>Remove</button>
            : state.can_keep_key && <form className="row" onSubmit={(e) => { e.preventDefault(); void run(async () => { await api('/api/jobs/reed-key', 'PUT', { key }); setKey(''); return 'The key is stored'; }); }}>
              <input className="input" type="password" autoComplete="off" aria-label="Reed key" placeholder="Key" value={key} onChange={(e) => setKey(e.target.value)} /><button className="btn" type="submit" disabled={busy || !key.trim()}>Add</button></form>}</div>
        <button className="cell" type="button" disabled={busy} onClick={() => jobs.current?.click()}><Icon name="download" /><span className="cell-main"><b>Import jobs</b><small>A JSON file with a list of jobs, for example from Indeed. Each needs a title and a company.</small></span></button>
        <button className="cell" type="button" disabled={busy} onClick={() => cv.current?.click()}><Icon name="file" /><span className="cell-main"><b>{state.cv ? 'Your CV: ' + state.cv.name : 'Add your CV'}</b><small>{state.cv ? 'Choose another file to replace it. It is listed under Your data, where you can delete it.' : 'PDF, Word or text. Its words are compared with each job, here on this machine.'}</small></span></button>
      </div>
      <input ref={jobs} type="file" accept="application/json,.json" hidden aria-label="File with jobs" onChange={(e) => {
        const file = e.target.files?.[0];
        e.target.value = '';
        if (file) void run(async () => {
          let list: unknown;
          try { list = JSON.parse(await file.text()); } catch { throw new Error('This file is not JSON.'); }
          const got = await api<{ imported: number; skipped: number }>('/api/jobs/import', 'POST', list);
          return `${got.imported} imported${got.skipped ? `, ${got.skipped} left out` : ''}. Press “Search now” to sort them.`;
        });
      }} />
      <input ref={cv} type="file" accept=".pdf,.docx,.txt,.md" hidden aria-label="CV file" onChange={(e) => {
        const file = e.target.files?.[0];
        e.target.value = '';
        if (file) void run(async () => { await api('/api/jobs/cv', 'PUT', { name: file.name, data: (await readAsDataURL(file)).split(',')[1] }); return 'Your CV is stored'; });
      }} />
    </>
  );
}
