import { useMemo, useState } from 'react';
import { copyText } from '../lib/util';
import { Icon } from '../shell/Icon';
import { app, navigate, toast } from '../state/app';
import { chat } from '../state/chat';
import { CATEGORIES, FAQ_ITEMS, GUIDE_ITEMS, type GuideCategory, type GuideExample } from './guideData';

export function Guide() {
  const [query, setQuery] = useState('');
  const [category, setCategory] = useState<'all' | GuideCategory | 'faq'>('all');

  const needle = query.trim().toLowerCase();

  const items = useMemo(() => {
    if (category === 'faq') return [];
    return GUIDE_ITEMS.filter((item) => {
      if (category !== 'all' && item.category !== category) return false;
      if (!needle) return true;
      const hay = [
        item.title, item.summary, item.where, item.note ?? '',
        ...item.steps,
        ...item.examples.flatMap((e) => [e.label, e.text, e.agent ?? '']),
      ].join(' ').toLowerCase();
      return hay.includes(needle);
    });
  }, [category, needle]);

  const faqs = useMemo(() => {
    if (category !== 'all' && category !== 'faq') return [];
    return FAQ_ITEMS.filter((f) => {
      if (!needle) return true;
      return [f.q, f.a, ...(f.steps ?? []), f.code ?? '', ...f.tags].join(' ').toLowerCase().includes(needle);
    });
  }, [category, needle]);

  const tryExample = (ex: GuideExample) => {
    if (ex.kind === 'chat') {
      chat.set({ draft: ex.text });
      navigate('/app/new');
      toast('Prompt loaded in New chat');
      return;
    }
    if (ex.kind === 'agent' && ex.agent) {
      app.set({ agentPreset: { agent: ex.agent, goal: ex.text } });
      navigate('/app/agents');
      toast(`Loaded ${ex.agent} example`);
    }
  };

  const copyExample = async (text: string) => {
    toast((await copyText(text)) ? 'Example copied' : 'Could not copy');
  };

  return (
    <div className="page page-wide" data-scroller="1">
      <div className="page-head-row">
        <div>
          <button className="link-btn back-link" type="button" onClick={() => navigate('/app/more')}>
            <Icon name="arrow-left" size="sm" />Back to More
          </button>
          <h1>Guide &amp; FAQs</h1>
          <p className="muted">How to use every feature in the Web &amp; PWA app with Ollama local models, OpenAI, or Claude API keys — with ready-to-run examples.</p>
        </div>
      </div>

      <label className="search guide-search">
        <Icon name="search" size="sm" />
        <input type="search" value={query} onChange={(e) => setQuery(e.target.value)}
          placeholder="Search features, slash commands, agents, or FAQs…" aria-label="Search guide and FAQs" />
        {query && <button className="icon-btn" type="button" aria-label="Clear search" onClick={() => setQuery('')}><Icon name="x" size="sm" /></button>}
      </label>

      <div className="pill-tabs" role="tablist" aria-label="Guide categories">
        {CATEGORIES.map((c) => (
          <button key={c.id} type="button" role="tab" aria-selected={category === c.id}
            className={'pill-tab' + (category === c.id ? ' on' : '')} onClick={() => setCategory(c.id)}>
            {c.label}
          </button>
        ))}
      </div>

      {items.length > 0 && (
        <div className="stack">
          {items.map((item) => (
            <article key={item.id} className="card stack">
              <div className="stack-sm">
                <div className="row wrap space-between">
                  <h2 className="card-title">{item.title}</h2>
                  <span className="chip">{item.where}</span>
                </div>
                <p className="muted">{item.summary}</p>
              </div>

              <ol className="guide-steps">
                {item.steps.map((step, i) => <li key={i}>{step}</li>)}
              </ol>

              <div className="stack-sm">
                {item.examples.map((ex, i) => (
                  <div key={i} className="example-box">
                    <div className="example-head">
                      <b>{ex.label}</b>
                      <div className="row">
                        {(ex.kind === 'chat' || ex.kind === 'agent') && (
                          <button className="mini-btn" type="button" onClick={() => tryExample(ex)}>
                            <Icon name={ex.kind === 'agent' ? 'cpu' : 'compose'} size="xs" />
                            {ex.kind === 'agent' ? 'Try in Agents' : 'Try in Chat'}
                          </button>
                        )}
                        <button className="mini-btn" type="button" onClick={() => void copyExample(ex.text)}>
                          <Icon name="copy" size="xs" />Copy
                        </button>
                      </div>
                    </div>
                    <pre className="code-mini"><code>{ex.text}</code></pre>
                  </div>
                ))}
              </div>

              {item.note && <p className="small muted guide-note">{item.note}</p>}
            </article>
          ))}
        </div>
      )}

      {faqs.length > 0 && (
        <section className="stack" aria-label="Frequently Asked Questions">
          <h2>Frequently Asked Questions ({faqs.length})</h2>
          <div className="group">
            {faqs.map((faq) => (
              <details key={faq.id} className="faq-item">
                <summary className="cell">
                  <span className="cell-main"><b>{faq.q}</b></span>
                  <Icon name="chevron" size="sm" />
                </summary>
                <p className="faq-body">{faq.a}</p>
                {faq.steps && <ol className="faq-steps">{faq.steps.map((step, i) => <li key={i}>{step}</li>)}</ol>}
                {faq.code && (
                  <div className="faq-code">
                    <pre className="code-mini"><code>{faq.code}</code></pre>
                    <button className="mini-btn" type="button" onClick={() => void copyExample(faq.code!)}><Icon name="copy" size="xs" />Copy</button>
                  </div>
                )}
              </details>
            ))}
          </div>
        </section>
      )}

      {items.length === 0 && faqs.length === 0 && (
        <div className="card">
          <p className="muted">No features or FAQs matched “{query}”. Try searching for <code>ollama</code>, <code>claude</code>, <code>openai</code>, <code>agent</code>, <code>folder</code>, or <code>iphone</code>.</p>
        </div>
      )}
    </div>
  );
}
