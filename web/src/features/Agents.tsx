import { useEffect, useRef, useState } from 'react';
import { ApiError, api, messageOf } from '../api/client';
import type { AgentDef, AgentRun } from '../api/types';
import { Markdown } from '../markdown/Markdown';
import { Icon } from '../shell/Icon';
import { app, currentModel, groupModels, labelOf, navigate, providerOf, toast } from '../state/app';
import { useStore } from '../state/store';
import { AGENT_EXAMPLES } from './guideData';

const STATE_LABEL: Record<AgentRun['state'], string> = {
  thinking: 'Thinking…',
  awaiting_approval: 'Waiting for approval',
  executing: 'Running tool…',
  done: 'Completed',
  halted: 'Stopped',
};

const isActive = (run: AgentRun | null) => !!run && run.state !== 'done' && run.state !== 'halted';

export function Agents() {
  const models = useStore(app, (s) => s.models);
  const groups = groupModels(models);
  const defaultModel = useStore(app, () => currentModel());
  const preset = useStore(app, (s) => s.agentPreset);

  const [catalog, setCatalog] = useState<AgentDef[]>([]);
  const [agentId, setAgentId] = useState('');
  const [model, setModel] = useState('');
  const [goal, setGoal] = useState('');
  const [runs, setRuns] = useState<AgentRun[]>([]);
  const [active, setActive] = useState<AgentRun | null>(null);
  const [disabled, setDisabled] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [deciding, setDeciding] = useState(false);
  const pollRef = useRef<number>(0);

  useEffect(() => {
    let live = true;
    void api<{ agents: AgentDef[] }>('/api/agents')
      .then((d) => {
        if (!live) return;
        const list = d.agents ?? [];
        setCatalog(list);
        setAgentId((cur) => cur || list[0]?.id || '');
      })
      .catch((err) => { if (live) toast('Could not load agents: ' + messageOf(err)); });

    void api<{ runs: AgentRun[] }>('/api/agent/runs')
      .then((d) => {
        if (!live) return;
        const list = d.runs ?? [];
        setRuns(list);
        if (list.length > 0) setActive((cur) => cur ?? list[0]!);
      })
      .catch((err) => {
        if (!live) return;
        if (err instanceof ApiError && err.status === 503) setDisabled(true);
      });

    return () => { live = false; };
  }, []);

  useEffect(() => {
    if (!model && defaultModel) setModel(defaultModel);
  }, [defaultModel, model]);

  useEffect(() => {
    if (!preset) return;
    setAgentId(preset.agent);
    setGoal(preset.goal);
    app.set({ agentPreset: null });
  }, [preset]);

  const activeId = active?.id ?? '';
  const activeRunning = isActive(active);

  useEffect(() => {
    clearTimeout(pollRef.current);
    if (!activeId || !activeRunning) return;
    let cancelled = false;
    const tick = async () => {
      try {
        const next = await api<AgentRun>(`/api/agent/runs/${activeId}`);
        if (cancelled) return;
        setActive(next);
        setRuns((prev) => [next, ...prev.filter((r) => r.id !== next.id)]);
        if (isActive(next)) pollRef.current = window.setTimeout(tick, 800);
      } catch (err) {
        if (cancelled) return;
        if (err instanceof ApiError && err.status) toast('Agent update failed: ' + err.message);
        else pollRef.current = window.setTimeout(tick, 2000);
      }
    };
    pollRef.current = window.setTimeout(tick, 700);
    return () => { cancelled = true; clearTimeout(pollRef.current); };
  }, [activeId, activeRunning]);

  const selected = catalog.find((a) => a.id === agentId);
  const chosenModel = model || defaultModel;
  const provider = providerOf(chosenModel);
  const example = AGENT_EXAMPLES[agentId] ?? '';

  const startRun = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = goal.trim();
    if (!agentId || !trimmed || submitting || disabled) return;
    setSubmitting(true);
    try {
      const started = await api<AgentRun>('/api/agent/runs', 'POST', {
        agent: agentId,
        goal: trimmed,
        model: chosenModel || undefined,
      });
      setActive(started);
      setRuns((prev) => [started, ...prev.filter((r) => r.id !== started.id)]);
    } catch (err) {
      if (err instanceof ApiError && err.status === 503) setDisabled(true);
      toast('Could not start agent: ' + messageOf(err));
    } finally {
      setSubmitting(false);
    }
  };

  const stopRun = async () => {
    if (!active) return;
    try {
      const updated = await api<AgentRun>(`/api/agent/runs/${active.id}/cancel`, 'POST');
      setActive(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
    } catch (err) {
      toast('Could not stop agent: ' + messageOf(err));
    }
  };

  const decide = async (approved: boolean) => {
    const p = active?.pending_approval;
    if (!active || !p || deciding) return;
    setDeciding(true);
    try {
      const updated = await api<AgentRun>(`/api/agent/runs/${active.id}/approvals/${p.step_id}`, 'POST', {
        action_digest: p.action_digest,
        approved,
      });
      setActive(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
    } catch (err) {
      toast('Decision failed: ' + messageOf(err));
    } finally {
      setDeciding(false);
    }
  };

  return (
    <div className="page page-wide" data-scroller="1">
      <div className="page-head-row">
        <div>
          <h1>Agents</h1>
          <p className="muted">Run 12 specialized workspace agents with Ollama, OpenAI, or Claude. Writes and web fetches always ask for your approval.</p>
        </div>
        <button className="btn sm" type="button" onClick={() => navigate('/app/guide')}><Icon name="book" size="sm" />Guide</button>
      </div>

      {disabled && (
        <div className="callout warn" role="status">
          <Icon name="shield" />
          <div>
            <b>Workspace runner is not active on this gateway</b>
            <p className="small muted">Agents need the sandboxed <code>workspace-runner</code> service (started automatically by <code>./.start.sh</code> on your Mac). On hosted servers without a workspace, use Chat slash commands like <code>/code-review</code> or run <code>go run ./cmd/agent</code> locally.</p>
          </div>
        </div>
      )}

      <form className="card stack" onSubmit={startRun}>
        <div className="agent-grid">
          <label className="field">
            <span>Agent role</span>
            <select className="input" aria-label="Agent role" value={agentId} onChange={(e) => setAgentId(e.target.value)} disabled={!catalog.length}>
              {catalog.map((a) => <option key={a.id} value={a.id}>{a.name} ({a.id})</option>)}
            </select>
          </label>
          <label className="field">
            <span>Model (Ollama or Cloud API)</span>
            <select className="input" aria-label="Agent model" value={chosenModel} onChange={(e) => setModel(e.target.value)} disabled={!models?.models.length}>
              {groups.length > 1
                ? groups.map((g) => <optgroup key={g.provider} label={g.provider}>{g.models.map((name) => <option key={name} value={name}>{labelOf(name)}</option>)}</optgroup>)
                : (models?.models ?? []).map((name) => <option key={name} value={name}>{labelOf(name)}</option>)}
            </select>
          </label>
        </div>

        {selected && (
          <div className="agent-meta">
            <p className="small">{selected.description}</p>
            <div className="chips">
              <span className="chip">{selected.step_budget} max steps</span>
              {selected.tools.map((t) => <span key={t} className="chip mono">{t}</span>)}
            </div>
          </div>
        )}

        <label className="field">
          <span>Goal</span>
          <textarea className="input area" rows={3} maxLength={4096} placeholder="Describe what the agent should inspect, explain, or change…"
            value={goal} onChange={(e) => setGoal(e.target.value)} required />
        </label>

        <div className="row wrap space-between">
          <p className="small muted">
            {provider
              ? `Cloud model (${provider}): workspace excerpts read by this agent are sent to ${provider}.`
              : chosenModel ? 'Local model (Ollama): workspace files stay on your own machine.' : ''}
          </p>
          <div className="row">
            {example && <button className="btn sm" type="button" onClick={() => setGoal(example)}>Use example</button>}
            {activeRunning
              ? <button className="btn sm danger" type="button" onClick={() => void stopRun()}><Icon name="stop" size="sm" />Stop</button>
              : <button className="btn sm primary" type="submit" disabled={disabled || submitting || !goal.trim() || !agentId}>Run agent</button>}
          </div>
        </div>
      </form>

      {active && (
        <section className="card stack" aria-label="Active agent run">
          <div className="row wrap space-between">
            <div className="chips">
              <span className={'pill ' + active.state}>{STATE_LABEL[active.state]}</span>
              <span className="chip">{active.agent}</span>
              <span className="chip mono">{labelOf(active.model)}{providerOf(active.model) ? ` · ${providerOf(active.model)}` : ' · Local'}</span>
              {active.tainted && <span className="pill warn">Tainted: external data read</span>}
            </div>
            <span className="small muted">{active.steps.length} {active.steps.length === 1 ? 'step' : 'steps'}</span>
          </div>

          <p className="small"><b>Goal:</b> {active.goal}</p>

          {active.pending_approval && (
            <div className="callout warn" role="alert">
              <Icon name="shield" />
              <div className="stack-sm">
                <b>Approval required: <code>{active.pending_approval.tool}</code></b>
                <p className="small">{active.pending_approval.reason}{active.pending_approval.taint_forced ? ' (enforced because untrusted external data was read)' : ''}</p>
                <pre className="code-mini"><code>{JSON.stringify(active.pending_approval.args, null, 2)}</code></pre>
                <div className="row">
                  <button className="btn sm primary" type="button" disabled={deciding} onClick={() => void decide(true)}>Approve</button>
                  <button className="btn sm danger" type="button" disabled={deciding} onClick={() => void decide(false)}>Reject</button>
                </div>
              </div>
            </div>
          )}

          {active.steps.length > 0 && (
            <details className="steps-box" open={active.state !== 'done'}>
              <summary>Steps ({active.steps.length})</summary>
              <ol className="step-list">
                {active.steps.map((s) => (
                  <li key={s.id}>
                    <div className="row wrap space-between">
                      <span><b>{s.seq}. {s.tool}</b> <code className="small">{formatArgs(s.args)}</code></span>
                      <span className={'chip ' + (s.decision === 'rejected' || s.decision === 'deny' ? 'danger' : '')}>{s.decision}</span>
                    </div>
                    {s.result && <p className="small muted step-out">{s.result.slice(0, 260)}{s.result.length > 260 ? '…' : ''}</p>}
                  </li>
                ))}
              </ol>
            </details>
          )}

          {active.state === 'done' && active.final_answer && (
            <div className="agent-answer">
              <h2>Result</h2>
              <Markdown text={active.final_answer} />
            </div>
          )}

          {active.state === 'halted' && (
            <div className="callout danger" role="alert">
              <div>
                <b>Run stopped</b>
                <p className="small">{active.halt_reason || 'The agent stopped before finishing.'}</p>
              </div>
            </div>
          )}
        </section>
      )}

      {runs.length > 1 && (
        <>
          <h2>Recent runs</h2>
          <div className="group">
            {runs.map((r) => (
              <button key={r.id} className="cell" type="button" onClick={() => setActive(r)}>
                <Icon name="cpu" size="sm" />
                <span className="cell-main">
                  <b>{r.agent} · {STATE_LABEL[r.state]}</b>
                  <small>{r.goal}</small>
                </span>
                <span className="small muted">{labelOf(r.model)}</span>
              </button>
            ))}
          </div>
        </>
      )}
    </div>
  );
}

function formatArgs(args: unknown): string {
  try {
    const text = JSON.stringify(args);
    return text.length > 140 ? text.slice(0, 140) + '…' : text;
  } catch {
    return '';
  }
}
