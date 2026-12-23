import { useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { copyText } from '../lib/util';
import { Icon, type IconName } from '../shell/Icon';
import { app, navigate, toast } from '../state/app';
import { chat } from '../state/chat';
import { CATEGORIES, FAQ_ITEMS, GUIDE_ITEMS, type FAQItem, type GuideCategory, type GuideExample, type GuideItem } from './guideData';

type CategoryId = 'all' | GuideCategory | 'faq';

const CATEGORY_META: Record<CategoryId, { icon: IconName; description: string }> = {
  all: { icon: 'grid', description: 'Every feature, ready-to-run prompt example, and frequently asked question.' },
  models: { icon: 'cpu', description: 'Run locally with Ollama or connect OpenAI, Claude, Gemini, and OpenRouter keys.' },
  chat: { icon: 'compose', description: 'Streaming replies, Thinking mode, branching, attachments, search, and sharing.' },
  skills: { icon: 'spark', description: 'Built-in slash commands for code review, debugging, writing, and planning.' },
  agents: { icon: 'bulb', description: '12 specialized read-only, write, and web agents with human-in-the-loop approval.' },
  create: { icon: 'image', description: 'Local image generation, photo editing, style transfer, GIFs, video, and carousels.' },
  tools: { icon: 'space', description: 'Buffer posting, Space documents, project folders, Projects, Dot, and Voice.' },
  security: { icon: 'shield', description: 'Two-step verification, passkeys, iPhone/Mac PWA install, HTTPS, and Cloudflare Tunnel.' },
  faq: { icon: 'book', description: 'Quick answers on privacy, agents, project folders, Cloudflare Tunnel, and troubleshooting.' },
};

function matchesGuide(item: GuideItem, needle: string): boolean {
  if (!needle) return true;
  return [
    item.title, item.summary, item.where, item.note ?? '',
    ...item.steps,
    ...item.examples.flatMap((e) => [e.label, e.text, e.prompt ?? '', e.agent ?? '']),
  ].join(' ').toLowerCase().includes(needle);
}

function matchesFaq(faq: FAQItem, needle: string): boolean {
  if (!needle) return true;
  return [faq.q, faq.a, ...(faq.steps ?? []), faq.code ?? '', ...faq.tags].join(' ').toLowerCase().includes(needle);
}

function guidesFor(category: CategoryId, list: GuideItem[]): GuideItem[] {
  if (category === 'faq') return [];
  if (category === 'all') return list;
  return list.filter((item) => item.category === category);
}

export function Guide() {
  const [query, setQuery] = useState('');
  const [category, setCategory] = useState<CategoryId>('all');
  const [openGuides, setOpenGuides] = useState<Set<string>>(() => new Set(GUIDE_ITEMS[0] ? [GUIDE_ITEMS[0].id] : []));
  const [openFaqs, setOpenFaqs] = useState<Set<string>>(() => new Set());
  const contentRef = useRef<HTMLElement>(null);
  const tabRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  const needle = query.trim().toLowerCase();

  const matchingGuides = useMemo(() => GUIDE_ITEMS.filter((item) => matchesGuide(item, needle)), [needle]);
  const matchingFaqs = useMemo(() => FAQ_ITEMS.filter((faq) => matchesFaq(faq, needle)), [needle]);

  const items = useMemo(() => guidesFor(category, matchingGuides), [category, matchingGuides]);
  const faqs = useMemo(() => (category === 'all' || category === 'faq' ? matchingFaqs : []), [category, matchingFaqs]);

  const counts = useMemo(() => {
    const map: Record<CategoryId, number> = {
      all: matchingGuides.length + matchingFaqs.length,
      models: 0, chat: 0, skills: 0, agents: 0, create: 0, tools: 0, security: 0,
      faq: matchingFaqs.length,
    };
    for (const item of matchingGuides) map[item.category]++;
    return map;
  }, [matchingGuides, matchingFaqs]);

  const selectCategory = (next: CategoryId) => {
    setCategory(next);
    contentRef.current?.scrollTo({ top: 0 });
    const nextGuides = guidesFor(next, matchingGuides);
    if (needle) {
      setOpenGuides(new Set(nextGuides.map((g) => g.id)));
    } else {
      setOpenGuides(new Set(nextGuides[0] ? [nextGuides[0].id] : []));
      setOpenFaqs(new Set());
    }
  };

  const onSearchChange = (value: string) => {
    setQuery(value);
    const nextNeedle = value.trim().toLowerCase();
    if (nextNeedle) {
      const matched = GUIDE_ITEMS.filter((item) => matchesGuide(item, nextNeedle));
      setOpenGuides(new Set(matched.map((item) => item.id)));
      setOpenFaqs(new Set());
    } else {
      const nextGuides = guidesFor(category, GUIDE_ITEMS);
      setOpenGuides(new Set(nextGuides[0] ? [nextGuides[0].id] : []));
      setOpenFaqs(new Set());
    }
  };

  const onTabKeyDown = (e: KeyboardEvent, idx: number) => {
    let nextIdx = -1;
    if (e.key === 'ArrowDown') nextIdx = (idx + 1) % CATEGORIES.length;
    else if (e.key === 'ArrowUp') nextIdx = (idx - 1 + CATEGORIES.length) % CATEGORIES.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = CATEGORIES.length - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    const target = CATEGORIES[nextIdx]!;
    selectCategory(target.id);
    tabRefs.current[target.id]?.focus();
  };

  const toggleGuide = (id: string) => {
    setOpenGuides((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleFaq = (id: string) => {
    setOpenFaqs((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const expandAll = () => {
    setOpenGuides((prev) => new Set([...prev, ...items.map((i) => i.id)]));
    setOpenFaqs((prev) => new Set([...prev, ...faqs.map((f) => f.id)]));
  };

  const collapseAll = () => {
    setOpenGuides((prev) => {
      const next = new Set(prev);
      for (const item of items) next.delete(item.id);
      return next;
    });
    setOpenFaqs((prev) => {
      const next = new Set(prev);
      for (const faq of faqs) next.delete(faq.id);
      return next;
    });
  };

  const openInChat = (ex: GuideExample) => {
    const text = ex.prompt ?? ex.text;
    chat.set({ draft: text });
    navigate('/app/new');
    toast('Example loaded in Chat — press Send');
  };

  const tryAgent = (ex: GuideExample) => {
    if (!ex.agent) return;
    app.set({ agentPreset: { agent: ex.agent, goal: ex.text } });
    navigate('/app/agents');
    toast(`Loaded ${ex.agent} example`);
  };

  const copyExample = async (text: string) => {
    toast((await copyText(text)) ? 'Example copied' : 'Could not copy');
  };

  const activeCategory = CATEGORIES.find((c) => c.id === category) ?? CATEGORIES[0]!;
  const totalVisible = items.length + faqs.length;
  const expandedCount = items.filter((i) => openGuides.has(i.id)).length + faqs.filter((f) => openFaqs.has(f.id)).length;
  const allExpanded = totalVisible > 0 && expandedCount === totalVisible;
  const noneExpanded = expandedCount === 0;

  return (
    <section className="guide-shell" aria-label="Guide and FAQs" data-scroller="1">
      <aside className="guide-sidebar" aria-label="Guide sections">
        <div className="guide-sidebar-head">
          <button className="link-btn back-link" type="button" onClick={() => navigate('/app/more')}>
            <Icon name="arrow-left" size="sm" />Back to More
          </button>
          <h1>Guide &amp; FAQs</h1>
        </div>

        <label className="search guide-search">
          <Icon name="search" size="sm" />
          <input
            type="search"
            value={query}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder="Search features, commands, FAQs…"
            aria-label="Search guide and FAQs"
          />
          {query && (
            <button className="icon-btn" type="button" aria-label="Clear search" onClick={() => onSearchChange('')}>
              <Icon name="x" size="sm" />
            </button>
          )}
        </label>

        <div className="guide-tabs" role="tablist" aria-label="Guide categories" aria-orientation="vertical">
          {CATEGORIES.map((c, idx) => (
            <button
              key={c.id}
              ref={(el) => { tabRefs.current[c.id] = el; }}
              id={`guide-tab-${c.id}`}
              type="button"
              role="tab"
              aria-selected={category === c.id}
              aria-controls="guide-panel"
              tabIndex={category === c.id ? 0 : -1}
              className={'guide-tab' + (category === c.id ? ' on' : '')}
              onClick={() => selectCategory(c.id)}
              onKeyDown={(e) => onTabKeyDown(e, idx)}
            >
              <Icon name={CATEGORY_META[c.id].icon} size="sm" />
              <span className="guide-tab-label">{c.label}</span>
              <span className="guide-tab-count">{counts[c.id]}</span>
            </button>
          ))}
        </div>
      </aside>

      <section
        id="guide-panel"
        role="tabpanel"
        aria-labelledby={`guide-tab-${category}`}
        className="guide-content"
        ref={contentRef}
        data-scroller="1"
      >
        <div className="guide-content-inner">
          <header className="guide-content-head">
            <div>
              <h2>{category === 'all' ? 'All Guides & FAQs' : activeCategory.label}</h2>
              <p className="muted small">{CATEGORY_META[category].description}</p>
            </div>
            {totalVisible > 0 && (
              <div className="guide-bulk-actions">
                <button className="btn sm" type="button" onClick={expandAll} disabled={allExpanded}>
                  Expand all
                </button>
                <button className="btn sm" type="button" onClick={collapseAll} disabled={noneExpanded}>
                  Collapse all
                </button>
              </div>
            )}
          </header>

          {items.length > 0 && (
            <div className="guide-list">
              {items.map((item) => {
                const isOpen = openGuides.has(item.id);
                const bodyId = `guide-body-${item.id}`;
                return (
                  <article key={item.id} className={'guide-acc' + (isOpen ? ' open' : '')}>
                    <button
                      type="button"
                      className="guide-acc-head"
                      aria-expanded={isOpen}
                      aria-controls={bodyId}
                      onClick={() => toggleGuide(item.id)}
                    >
                      <span className="guide-acc-text">
                        <span className="guide-acc-top">
                          <span className="card-title">{item.title}</span>
                          <span className="chip">{item.where}</span>
                        </span>
                        <span className="muted small">{item.summary}</span>
                      </span>
                      <span className="guide-acc-right">
                        <span className="chip">{item.examples.length} {item.examples.length === 1 ? 'example' : 'examples'}</span>
                        <Icon name="chevron" size="sm" />
                      </span>
                    </button>

                    {isOpen && (
                      <div id={bodyId} className="guide-acc-body stack">
                        <ol className="guide-steps">
                          {item.steps.map((step, i) => <li key={i}>{step}</li>)}
                        </ol>

                        <div className="stack-sm">
                          {item.examples.map((ex, i) => (
                            <div key={i} className="example-box">
                              <div className="example-head">
                                <b>{ex.label}</b>
                                <div className="example-actions">
                                  {ex.kind === 'agent' && ex.agent && (
                                    <button
                                      className="example-link"
                                      type="button"
                                      title="Load this goal in the Agents tab"
                                      onClick={() => tryAgent(ex)}
                                    >
                                      <Icon name="cpu" size="xs" />
                                      <span>Try in Agents</span>
                                    </button>
                                  )}
                                  <button
                                    className={'example-link' + (ex.kind === 'chat' ? '' : ' secondary')}
                                    type="button"
                                    title="Open this text in the chat window ready to send"
                                    onClick={() => openInChat(ex)}
                                  >
                                    <Icon name="arrow-up-right" size="xs" />
                                    <span>{ex.kind === 'chat' || ex.kind === 'agent' ? 'Try in Chat' : 'Ask in Chat'}</span>
                                  </button>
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
                      </div>
                    )}
                  </article>
                );
              })}
            </div>
          )}

          {faqs.length > 0 && (
            <section className="guide-faq-section" aria-label="Frequently Asked Questions">
              {category === 'all' && <h3 className="guide-section-title">Frequently Asked Questions ({faqs.length})</h3>}
              <div className="group">
                {faqs.map((faq) => {
                  const isOpen = openFaqs.has(faq.id);
                  const panelId = `faq-body-${faq.id}`;
                  return (
                    <div key={faq.id} className={'faq-item' + (isOpen ? ' open' : '')}>
                      <button
                        type="button"
                        className="cell faq-trigger"
                        aria-expanded={isOpen}
                        aria-controls={panelId}
                        onClick={() => toggleFaq(faq.id)}
                      >
                        <span className="cell-main"><b>{faq.q}</b></span>
                        <Icon name="chevron" size="sm" />
                      </button>
                      {isOpen && (
                        <div id={panelId} className="faq-panel">
                          <p className="faq-body">{faq.a}</p>
                          {faq.steps && (
                            <ol className="faq-steps">
                              {faq.steps.map((step, i) => <li key={i}>{step}</li>)}
                            </ol>
                          )}
                          {faq.code && (
                            <div className="faq-code">
                              <pre className="code-mini"><code>{faq.code}</code></pre>
                              <button className="mini-btn" type="button" onClick={() => void copyExample(faq.code!)}>
                                <Icon name="copy" size="xs" />Copy
                              </button>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </section>
          )}

          {totalVisible === 0 && (
            <div className="card stack-sm">
              <p className="muted">
                No features or FAQs matched “{query}” in {activeCategory.label}. Try searching for <code>ollama</code>, <code>claude</code>, <code>openai</code>, <code>agent</code>, <code>folder</code>, or <code>iphone</code>.
              </p>
              {category !== 'all' && counts.all > 0 && (
                <div>
                  <button className="btn sm" type="button" onClick={() => selectCategory('all')}>
                    Show all {counts.all} matches across all sections
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      </section>
    </section>
  );
}
