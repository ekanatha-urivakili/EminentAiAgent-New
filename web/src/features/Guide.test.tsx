import { describe, expect, it, vi } from 'vitest';
import samples from '../api/samples.json';
import { AGENT_EXAMPLES, CATEGORIES, FAQ_ITEMS, GUIDE_ITEMS } from './guideData';

describe('Guide & FAQs coverage', () => {
  it('documents every built-in slash skill and all 12 agent roles with examples', () => {
    const allText = GUIDE_ITEMS.flatMap((g) => [g.title, g.summary, ...g.steps, ...g.examples.map((e) => e.text)]).join('\n');
    for (const { id } of samples.skills.skills) { // the list of the gateway
      expect(allText, `missing skill ${id}`).toContain('/' + id + ' ');
    }
    for (const agent of ['engineer', 'code-reviewer', 'security-auditor', 'debugger', 'test-writer', 'refactorer', 'architect', 'explorer', 'doc-writer', 'sql-reviewer', 'devops-reviewer', 'researcher']) {
      expect(AGENT_EXAMPLES[agent], `missing example for ${agent}`).toBeTruthy();
      expect(GUIDE_ITEMS.some((g) => g.examples.some((e) => e.agent === agent)), `missing guide example for ${agent}`).toBe(true);
    }
  });

  it('covers Ollama, OpenAI, Claude, and key PWA/security FAQs', () => {
    expect(CATEGORIES.length).toBeGreaterThanOrEqual(8);
    expect(FAQ_ITEMS.length).toBeGreaterThanOrEqual(15);
    const faqText = FAQ_ITEMS.map((f) => `${f.q} ${f.a}`).join('\n').toLowerCase();
    for (const topic of ['ollama', 'openai', 'claude', 'tainted', 'approval', 'passkey', 'buffer', 'offline']) {
      expect(faqText, `missing FAQ topic ${topic}`).toContain(topic);
    }
  });

  it('explains the tunnel for an iPhone, with Access before the address goes live, and project folders', () => {
    expect(new Set(FAQ_ITEMS.map((f) => f.id)).size).toBe(FAQ_ITEMS.length);
    const faq = (id: string) => FAQ_ITEMS.find((f) => f.id === id)!;
    const steps = faq('tunnel-setup').steps!;
    const at = (text: string) => steps.findIndex((step) => step.includes(text));
    expect(at('Access controls')).toBe(0);
    expect(at('Published application')).toBeGreaterThan(at('Access controls'));
    expect(at('Add to Home Screen')).toBeGreaterThan(at('Published application'));
    expect(steps.join(' ')).toContain('http://gateway:8080');
    expect(faq('tunnel-setup').code).toContain('bash host/tunnel.sh https://');
    expect(faq('agents-folder').code).toContain('bash host/workspace.sh');
    for (const id of ['tunnel-domain', 'tunnel-safety', 'tunnel-errors', 'tunnel-off', 'folder-macos-permission', 'folder-safety']) expect(faq(id), id).toBeTruthy();
  });

  it('gives every sidebar category content and clean ready-to-send chat prompts', () => {
    for (const cat of CATEGORIES) {
      if (cat.id === 'all' || cat.id === 'faq') continue;
      expect(GUIDE_ITEMS.some((item) => item.category === cat.id), `empty category ${cat.id}`).toBe(true);
    }
    const chatExamples = GUIDE_ITEMS.flatMap((g) => g.examples).filter((e) => e.kind === 'chat');
    expect(chatExamples.length).toBeGreaterThanOrEqual(15);
    for (const ex of chatExamples) {
      const sent = ex.prompt ?? ex.text;
      expect(sent.trim().length).toBeGreaterThan(0);
      expect(sent).not.toMatch(/^Attach\s+\S+,\s+then ask:/i);
    }
  });
});

describe('Model provider grouping and routing', () => {
  it('groups local Ollama models first, followed by sorted cloud providers, and routes /app/guide', async () => {
    const noop = () => {};
    vi.stubGlobal('location', { pathname: '/app/' });
    vi.stubGlobal('window', { addEventListener: noop, setTimeout, clearTimeout });
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: noop });
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: noop }));

    const { groupModels, routeOf } = await import('../state/app');
    const models = {
      default: 'qwen3.5:4b',
      models: ['qwen3.5:4b', 'openai/gpt-6.2-sol', 'anthropic/claude-opus-5-6', 'llama3:8b'],
      installed: [
        { name: 'qwen3.5:4b', capabilities: ['completion', 'vision', 'thinking'] },
        { name: 'llama3:8b', capabilities: ['completion'] },
        { name: 'openai/gpt-6.2-sol', provider: 'OpenAI' },
        { name: 'anthropic/claude-opus-5-6', provider: 'Anthropic', capabilities: ['completion', 'vision', 'thinking'] },
      ],
      voice: false, images: false, video: false, image_models: [], style_match: '',
      photo_edit: { match: '', except: '' },
    };
    expect(groupModels(models)).toEqual([
      { provider: 'Local (Ollama)', models: ['qwen3.5:4b', 'llama3:8b'] },
      { provider: 'Anthropic', models: ['anthropic/claude-opus-5-6'] },
      { provider: 'OpenAI', models: ['openai/gpt-6.2-sol'] },
    ]);
    expect(routeOf('/app/guide')).toEqual({ tab: 'more', page: 'guide' });
    expect(routeOf('/app/agents')).toEqual({ tab: 'agents' });
    vi.unstubAllGlobals();
  });
});
