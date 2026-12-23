'use strict';
// Runs in a sandboxed frame without an origin, a network or a session (see diagrams.go). It gets the text of a
// diagram, draws it with the viewer of draw.io, and sends back a picture and a file that draw.io can open.

const MAX_CODE = 50000;

// The usual colors of draw.io in place of Mermaid's. Colors that the diagram sets itself stay.
const COLORS = [
  [/shape=cylinder/, '#d5e8d4', '#82b366'], // storage
  [/shape=hexagon/, '#ffe6cc', '#d79b00'], // queues
  [/^rhombus/, '#fff2cc', '#d6b656'], // decisions
  [/./, '#dae8fc', '#6c8ebf'],
];
function recolor(style) {
  const [, fill, line] = COLORS.find(([kind]) => kind.test(style));
  return style.replace(/#ECECFF\b/gi, fill).replace(/#9370DB\b/gi, line).replace(/#ffffde\b/gi, '#f5f5f5').replace(/#aaaa33\b/gi, '#b3b3b3')
    .replace(/fontFamily=Trebuchet MS,[^;]*/, 'fontFamily=Helvetica').replace(/fontSize=16;/, 'fontSize=14;');
}

// Pictures sit on a white card in every theme, so only the light color of each pair is needed.
const lightOnly = (text) => text.replace(/light-dark\(((?:[^(),]|\([^()]*\))+),(?:[^()]|\([^()]*\))*\)/g, (_, light) => light.trim());

// Small models often leave a quote behind the label of an arrow: a -->|"SQL"|" b
const repair = (code) => code.replace(/\|"([^"|\n]*)"\|"/g, '|"$1"|');

function toXml(code) {
  if (code.startsWith('<')) {
    const root = mxUtils.parseXml(code).documentElement;
    if (root.nodeName !== 'mxfile') return code;
    const page = root.getElementsByTagName('diagram')[0]; // the first page
    if (!page) throw new Error('the file has no page');
    const model = page.getElementsByTagName('mxGraphModel')[0];
    return model ? mxUtils.getXml(model) : Graph.decompress(mxUtils.getTextContent(page).trim());
  }
  const xml = mxMermaidToDrawio.parseText(repair(code), null, null);
  if (!xml) throw new Error('this kind of diagram is not known');
  return lightOnly(xml).replace(/ style="([^"]*)"/g, (_, style) => ` style="${recolor(style)}"`);
}

// The picture is only ever shown as an image, where nothing in it can run. A saved copy could be opened as a page.
function clean(svg) {
  for (const el of [...svg.querySelectorAll('*'), svg]) {
    if (/^(script|iframe|object|embed|link|meta|base|form)$/i.test(el.localName)) { el.remove(); continue; }
    for (const { name, value } of [...el.attributes]) {
      if (/^on/i.test(name) || (/(^|:)(href|src)$/i.test(name) && !/^(#|data:image\/)/i.test(value.trim()))) el.removeAttribute(name);
    }
  }
}

// Mermaid's own layout can put one group over another and hide its boxes. The layout for groups that comes with
// draw.io keeps them apart. Without it, the picture is the one of Mermaid.
function arrange(graph, code) {
  if (typeof ElkLayout !== 'function' || !/^\s*(flowchart|graph)\b/.test(code) || !/^\s*subgraph\b/m.test(code)) return Promise.resolve();
  const direction = { LR: 'RIGHT', RL: 'LEFT', BT: 'UP' }[code.match(/^\s*\w+\s+(\w+)/)?.[1]] ?? 'DOWN';
  const options = {
    'elk.direction': direction, 'elk.hierarchyHandling': 'INCLUDE_CHILDREN', 'elk.spacing.nodeNode': '40', 'elk.layered.spacing.nodeNodeBetweenLayers': '60',
  };
  return new Promise((resolve) => {
    let late = false;
    setTimeout(() => { late = true; resolve(); }, 5000);
    const layout = new ElkLayout(graph, 'layered', options, { edgeStyleMode: 'orthogonalEdgeStyle', corners: 'rounded', mermaidPolicy: true });
    layout.prepare(graph.getDefaultParent(), (err, apply) => { if (!err && !late) apply(); resolve(); });
  });
}

async function draw(code) {
  if (code.length > MAX_CODE) throw new Error('the diagram is too long');
  const doc = mxUtils.parseXml(toXml(code));
  if (doc.getElementsByTagName('parsererror').length || doc.documentElement.nodeName !== 'mxGraphModel') throw new Error('this is not a draw.io diagram');
  const holder = document.createElement('div');
  document.body.append(holder);
  const graph = new Graph(holder);
  try {
    graph.setEnabled(false);
    new mxCodec(doc).decode(doc.documentElement, graph.getModel());
    if (!Object.values(graph.getModel().cells).some((cell) => cell.vertex)) throw new Error('there is nothing to draw');
    await arrange(graph, code);
    const svg = graph.getSvg('#ffffff', 1, 10, false, null, true, null, null, null, null, null, 'light');
    clean(svg);
    return {
      svg: lightOnly(mxUtils.getXml(svg)),
      file: '<mxfile host="EminentAI"><diagram name="Page-1">' + mxUtils.getXml(new mxCodec().encode(graph.getModel())) + '</diagram></mxfile>',
    };
  } finally {
    graph.destroy();
    holder.remove();
  }
}

// This frame has no origin of its own to name, and frame-ancestors lets only this app embed it.
const send = (message) => parent.postMessage(message, '*');
addEventListener('message', async (event) => {
  if (event.source !== parent || typeof event.data?.code !== 'string') return;
  const { id, code } = event.data;
  try { send({ id, ...await draw(code.trim()) }); } catch (err) { send({ id, error: String(err?.message ?? err).slice(0, 300) }); }
});
send({ ready: typeof Graph === 'function' && typeof mxMermaidToDrawio === 'function' });
