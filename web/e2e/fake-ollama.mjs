// Answers like Ollama, without a model. What the message says decides how the reply goes.
import { createServer } from 'node:http';

const pause = (ms) => new Promise((done) => setTimeout(done, ms));
createServer(async (req, res) => {
  let raw = '';
  for await (const part of req) raw += part;
  const json = (v) => { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); };
  if (req.url === '/api/version') return json({ version: '0.0.0-fake' });
  if (req.url === '/api/tags') return json({ models: [{ name: 'fake:1b', capabilities: ['completion', 'thinking', 'vision'] }, { name: 'other:1b', capabilities: ['completion'] }] });
  if (req.url === '/api/ps') return json({ models: [{ name: 'fake:1b', context_length: 8192 }] });
  if (req.url === '/api/show') return json({ capabilities: ['completion', 'thinking', 'vision'], model_info: {} });
  // The picture engine: every picture is this one, and a prompt with "slow" takes a while, and "endless" longer than a test.
  const PNG = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
  if (req.url === '/sdcpp/v1/img_gen') return json({ id: `${/endless/.test(raw) ? Date.now() + 60000 : /slow/.test(raw) ? Date.now() + 2500 : 0}`, status: 'generating', progress: {} });
  if (req.url.startsWith('/sdcpp/v1/jobs/')) {
    return json(Date.now() < Number(req.url.split('/')[4]) ? { id: req.url.split('/')[4], status: 'generating', progress: { stage: 'sampling', pass: 1, completed: 1, total: 4 } }
      : { id: '0', status: 'completed', result: { images: [{ b64_json: PNG }] } });
  }
  if (req.url !== '/api/chat') return json({});
  const body = JSON.parse(raw);
  const asked = body.messages?.at(-1)?.content ?? '';
  const line = (message, more = {}) => res.write(JSON.stringify({ model: body.model, message: { role: 'assistant', content: '', ...message }, done: false, ...more }) + '\n');
  if (!body.stream) return json({ model: body.model, message: { role: 'assistant', content: 'Fake title' }, done: true });
  const slow = /slow/.test(asked);
  const text = /what do you know/.test(asked) ? 'All I got: ' + body.messages.map((m) => m.content + (m.images ? ` (${m.images.length} picture)` : '')).join(' / ').replace(/[<>*`]/g, '')
    : /drawing/.test(asked) ? 'Here:\n\n```mermaid\nflowchart TB\n  subgraph data["Data"]\n    db[("Orders")]\n  end\n  api["API (v2)"] -->|"SQL"| db\n  x["<img src=x onerror=alert(1)>"] --> api\n```\n\nAnd:\n\n```mermaid\nnothing known\n```\n\nDone.'
    : /markup/.test(asked) ? 'Before <img src=x onerror="document.title=\'hacked\'"> and [link](javascript:alert`1`) after'
    : /long|slow/.test(asked) ? Array.from({ length: 60 }, (_, i) => `Line ${i + 1} of the reply.`).join('\n\n') : `Reply from **${body.model}** with \`code\`.`;
  if (body.tools) { // an agent: its goal says what to do, and its answer repeats what the tool said
    const goal = body.messages.map((m) => m.content).join('\n').match(/(read|write) (\S+\.txt)(?:: (.*))?/);
    if (body.messages.at(-1).role === 'tool' || !goal) line({ content: 'The tool said: ' + asked });
    else line({ tool_calls: [{ function: goal[1] === 'read' ? { name: 'read_file', arguments: { path: goal[2] } } : { name: 'write_file', arguments: { path: goal[2], content: goal[3] + '\nsecond line' } } }] });
    line({}, { done: true, done_reason: 'stop', eval_count: 5 });
    return res.end();
  }
  if (body.think) line({ thinking: 'Let me think.' });
  for (const word of text.split(/(?<= |\n)/)) { line({ content: word }); if (slow) await pause(40); if (res.destroyed) return; }
  line({}, { done: true, done_reason: 'stop', eval_count: 12, total_duration: 5e8 });
  res.end();
}).listen(11434);
