'use strict';
const $ = id => document.getElementById(id);
const EVERY = 5000;
const VERBS = {
  start: { label: 'Iniciar', doing: 'Iniciando', done: 'iniciou' },
  stop: { label: 'Parar', doing: 'Parando', done: 'parou' },
  restart: { label: 'Reiniciar', doing: 'Reiniciando', done: 'reiniciou' },
};

function el(tag, props = {}, ...kids) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids);
  return e;
}
const num = (n, d) => n.toLocaleString('pt-BR', { maximumFractionDigits: d, minimumFractionDigits: d });
const size = b => b >= 1e9 ? num(b / 1e9, 1) + ' GB' : num(b / 1e6, 0) + ' MB';
const pct = v => v == null ? '...' : num(v, 1) + '%';
const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
const running = c => c.state === 'running';

function duration(s) {
  if (s < 3600) return `${Math.max(1, Math.floor(s / 60))} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  return plural(Math.floor(s / 86400), 'dia', 'dias');
}

// O Docker manda o tempo em inglês: "Up 34 minutes", "Exited (0) 2 hours ago".
function since(status) {
  const m = status.match(/(\d+|an?) (second|minute|hour|day|week|month|year)/);
  if (!m) return '';
  const n = +m[1] || 1;
  const names = { second: ['s', 's'], minute: ['min', 'min'], hour: ['h', 'h'], day: ['dia', 'dias'], week: ['semana', 'semanas'], month: ['mês', 'meses'], year: ['ano', 'anos'] };
  return ` há ${plural(n, ...names[m[2]])}`;
}

function health(c) {
  const t = since(c.status);
  if (c.state === 'exited') {
    const code = c.status.match(/\((\d+)\)/)?.[1];
    // 137 e 143 são o normal de quem foi parado pelo Docker.
    return ['0', '137', '143', undefined].includes(code) ? ['off', 'Parado' + t] : ['bad', `Caiu${t}, código ${code}`];
  }
  if (c.state === 'restarting') return ['wait', 'Reiniciando sem parar'];
  if (!running(c)) return ['off', { paused: 'Pausado', created: 'Nunca iniciado', dead: 'Com falha' }[c.state] || c.state];
  if (c.status.includes('unhealthy')) return ['bad', 'Com problema, ligado' + t];
  if (c.status.includes('starting')) return ['wait', 'Iniciando'];
  return ['ok', 'No ar' + t];
}
const RANK = ['off', 'ok', 'wait', 'bad'];

// ghcr.io/dono/app:1.2.0 vira "app 1.2.0". O nome completo fica na dica.
function image(name) {
  if (name.startsWith('sha256:')) return name.slice(7, 19);
  const [, repo, tag] = name.split('@')[0].match(/([^/:]+)(?::([^/]+))?$/) || [, name];
  return tag ? `${repo} ${tag}` : repo;
}

/* ---------- API ---------- */

async function call(path, opt) {
  let r;
  try { r = await fetch(path, opt); } catch { throw Error('Sem conexão com a VPS. Confira se o Tailscale está ligado.'); }
  if (!r.ok) {
    let m = 'erro ' + r.status;
    try { m = (await r.json()).error || m; } catch { /* resposta sem JSON */ }
    throw Error(m[0].toUpperCase() + m.slice(1) + '.');
  }
  return r;
}
const api = (project, rest) => `/api/projects/${encodeURIComponent(project)}/${rest}`;

/* ---------- Uso da VPS ---------- */

function gauge(name) {
  const g = { value: el('b'), note: el('small'), fill: el('i') };
  g.box = el('div', { className: 'gauge' }, el('h2', { textContent: name }), el('p', {}, g.value, g.note), el('div', { className: 'level' }, g.fill));
  $('host').append(g.box);
  return g;
}
const gauges = { cpu: gauge('CPU'), mem: gauge('Memória'), disk: gauge('Disco') };

function drawHost(h) {
  const set = (g, value, note, level) => {
    g.value.textContent = value;
    g.note.textContent = note;
    g.fill.style.width = Math.min(100, level) + '%';
    g.box.classList.toggle('hot', level >= 85);
  };
  set(gauges.cpu, pct(h.cpu), '', h.cpu || 0);
  set(gauges.mem, size(h.memUsed), ' de ' + size(h.memTotal), h.memUsed / (h.memTotal || 1) * 100);
  set(gauges.disk, size(h.diskUsed), ' de ' + size(h.diskTotal), h.diskUsed / (h.diskTotal || 1) * 100);
}

/* ---------- Projetos ---------- */

let state = null, busy = null, okAt = 0;
const cards = new Map(); // nome -> card, para só trocar o texto a cada leitura

function row(cls, name, tag) {
  const r = { dot: el('i'), status: el('span'), extra: el('span'), cpu: el('span'), mem: el('span'), acts: el('div', { className: 'acts' }) };
  r.cpuBox = el('div', { className: 'n' }, r.cpu, el('small', { textContent: 'CPU' }));
  r.memBox = el('div', { className: 'n' }, r.mem, el('small', { textContent: 'RAM' }));
  r.box = el('div', { className: cls }, r.dot,
    el('div', {}, el(tag, { className: 'name', textContent: name }), el('div', { className: 'sub' }, r.status, r.extra)),
    r.cpuBox, r.memBox, r.acts);
  return r;
}
function fill(r, [kind, text], extra, list) {
  const up = list.filter(running);
  r.dot.className = 'dot ' + kind;
  r.status.className = 't-' + kind;
  r.status.textContent = text;
  r.extra.textContent = extra ? ' · ' + extra : '';
  r.cpuBox.style.visibility = r.memBox.style.visibility = up.length ? '' : 'hidden';
  r.cpu.textContent = pct(up.some(c => c.cpu == null) ? null : up.reduce((a, c) => a + c.cpu, 0));
  r.mem.textContent = size(up.reduce((a, c) => a + c.mem, 0));
}
function button(text, label, cls, onclick, disabled) {
  const b = el('button', { textContent: text, className: cls, onclick, disabled: !!disabled });
  b.setAttribute('aria-label', label);
  return b;
}

function card(p) {
  const up = p.containers.filter(running).length, single = p.containers.length === 1;
  const shape = JSON.stringify([p.containers.map(c => [c.name, c.image]), up > 0, up < p.containers.length, busy]);
  let k = cards.get(p.name);
  if (!k || k.shape !== shape) {
    const focused = k?.box.contains(document.activeElement) ? document.activeElement.getAttribute('aria-label') : null;
    const next = { shape, box: el('article', { className: 'p' }), head: row('head', p.name, 'h2'), rows: [] };
    next.box.append(next.head.box);
    const logBtn = c => button('Logs', 'Logs de ' + c.name, 'quiet', () => openLogs(p.name, c.name));
    if (single) next.head.acts.append(logBtn(p.containers[0]));
    for (const a of up ? (up < p.containers.length ? ['start', 'restart', 'stop'] : ['restart', 'stop']) : ['start']) {
      const mine = busy?.project === p.name && busy.action === a;
      next.head.acts.append(button(mine ? VERBS[a].doing : VERBS[a].label, `${VERBS[a].label} ${p.name}`, a === 'start' && !up ? 'main' : '', () => act(p.name, a), busy));
    }
    if (!single) for (const c of p.containers) {
      const r = row('c', c.name, 'div');
      r.acts.append(logBtn(c));
      next.rows.push(r);
      next.box.append(r.box);
    }
    k?.box.replaceWith(next.box);
    cards.set(p.name, k = next);
    if (focused) [...k.box.querySelectorAll('button')].find(b => b.getAttribute('aria-label') === focused)?.focus({ preventScroll: true });
  }
  const states = p.containers.map(health);
  if (single) {
    fill(k.head, states[0], image(p.containers[0].image), p.containers);
    k.head.extra.title = p.containers[0].image;
  } else {
    const worst = states.reduce((a, b) => RANK.indexOf(b[0]) > RANK.indexOf(a[0]) ? b : a);
    const kind = up && up < p.containers.length && worst[0] === 'ok' ? 'wait' : worst[0];
    fill(k.head, [kind, up ? `${up} de ${p.containers.length} no ar` : 'Parado'], '', p.containers);
    p.containers.forEach((c, i) => { fill(k.rows[i], states[i], image(c.image), [c]); k.rows[i].extra.title = c.image; });
  }
  return k.box;
}

function verdict(projects) {
  const bad = projects.filter(p => p.containers.some(c => ['bad', 'wait'].includes(health(c)[0])));
  const off = projects.filter(p => !bad.includes(p) && p.containers.some(c => !running(c)));
  if (!projects.length) return 'Nenhum projeto ainda';
  if (bad.length) return bad.length === 1 ? `${bad[0].name} precisa de atenção` : `${bad.length} projetos precisam de atenção`;
  if (off.length) return off.length === 1 ? `${off[0].name} não está completo no ar` : `${off.length} projetos não estão completos no ar`;
  return 'Tudo no ar';
}

function drawProjects(s) {
  const all = s.projects.flatMap(p => p.containers);
  $('verdict').textContent = verdict(s.projects);
  $('facts').textContent = `${plural(s.projects.length, 'projeto', 'projetos')}, ${all.filter(running).length} de ${plural(all.length, 'container', 'containers')} no ar. VPS ligada há ${duration(s.host.uptime)}.`;
  const boxes = s.projects.map(card);
  for (const name of cards.keys()) if (!s.projects.some(p => p.name === name)) cards.delete(name);
  const list = $('list');
  if (!boxes.length) list.replaceChildren(el('p', { className: 'empty', textContent: 'Suba um projeto com docker compose na VPS e ele aparece aqui.' }));
  else if (boxes.length !== list.children.length || boxes.some((b, i) => b !== list.children[i])) list.replaceChildren(...boxes);
  $('loose').hidden = !s.loose;
  $('loose').textContent = `${plural(s.loose, 'container criado', 'containers criados')} fora do Compose não ${s.loose === 1 ? 'aparece' : 'aparecem'} aqui.`;
}

/* ---------- Leitura periódica ---------- */

function connection(message) {
  document.body.classList.toggle('stale', !!message && !!state);
  $('live').classList.toggle('off', !!message);
  $('err').hidden = !message;
  $('err').textContent = message || '';
  $('when').textContent = okAt ? (message ? 'Parou às ' : '') + new Date(okAt).toLocaleTimeString('pt-BR') : 'Sem dados';
  if (message && !state) $('verdict').textContent = 'Sem dados da VPS';
}
async function load() {
  try {
    state = await (await call('/api/state')).json();
    okAt = Date.now();
    drawHost(state.host);
    drawProjects(state);
    connection('');
  } catch (e) { connection(e.message); }
}

/* ---------- Ações ---------- */

function ask(title, text, yes, danger) {
  return new Promise(done => {
    const d = $('ask');
    $('ask-title').textContent = title;
    $('ask-text').textContent = text;
    $('ask-yes').textContent = yes;
    $('ask-yes').className = danger ? 'danger' : 'main';
    let answer = false;
    $('ask-yes').onclick = () => { answer = true; d.close(); };
    $('ask-no').onclick = () => d.close();
    d.onclose = () => done(answer);
    d.showModal();
    $('ask-no').focus();
  });
}
let toastTimer;
function toast(text) {
  $('toast').textContent = text;
  $('toast').classList.add('on');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $('toast').classList.remove('on'), 5000);
}
async function act(project, action) {
  if (busy) return;
  const v = VERBS[action];
  if (action !== 'start') {
    const effect = project === 'caddy' ? 'Os sites públicos servidos por ele ficam fora do ar' : 'Ele fica fora do ar';
    if (!await ask(`${v.label} ${project}?`, effect + (action === 'stop' ? ' até você iniciar de novo.' : ' por alguns segundos.'), v.label, action === 'stop')) return;
  }
  busy = { project, action };
  drawProjects(state);
  let result = `${project} ${v.done}.`;
  try { await call(api(project, action), { method: 'POST', headers: { 'X-Projerchestral': '1' } }); }
  catch (e) { result = e.message; }
  busy = null;
  await load();
  if (state) drawProjects(state);
  toast(result);
}

/* ---------- Logs ---------- */

let open = null, raw = '';
function drawLogs() {
  const body = $('logs-body'), want = $('logs-filter').value.trim().toLowerCase();
  const all = raw.split('\n').filter(Boolean);
  const lines = want ? all.filter(l => l.toLowerCase().includes(want)) : all;
  const top = body.scrollTop;
  body.replaceChildren(...lines.map(l => {
    const [, at, rest] = l.match(/^(\d{4}-\d\d-\d\dT\S+Z) ?(.*)$/) || [, '', l];
    const text = rest.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, ''); // cores de terminal
    const kind = /\b(ERROR|FATAL|PANIC|panic:)|"?level"?[=:]\s*"?(error|fatal|panic)/.test(text) ? ' bad' : /\bWARN(ING)?\b|"?level"?[=:]\s*"?warn/.test(text) ? ' wait' : '';
    const when = at ? new Date(at) : null;
    return el('div', { className: 'ln' + kind }, el('time', { textContent: when ? when.toLocaleTimeString('pt-BR') : '', title: when ? when.toLocaleString('pt-BR') : '' }), el('span', { textContent: text }));
  }));
  $('logs-foot').textContent = want ? `${plural(lines.length, 'linha', 'linhas')} de ${all.length} com "${want}"` : all.length ? `Últimas ${plural(all.length, 'linha', 'linhas')}` : 'Este container ainda não escreveu nada.';
  body.scrollTop = $('logs-follow').checked ? body.scrollHeight : top;
}
async function readLogs() {
  const mine = open;
  try {
    const text = await (await call(api(mine.project, 'logs/' + encodeURIComponent(mine.name)))).text();
    if (open !== mine || (text === raw && mine.read)) return;
    raw = text;
    mine.read = true;
    drawLogs();
  } catch (e) { if (open === mine) $('logs-foot').textContent = e.message; }
}
async function openLogs(project, name) {
  const mine = open = { project, name };
  raw = '';
  $('logs-title').textContent = name;
  $('logs-filter').value = '';
  $('logs-follow').checked = true;
  $('logs-body').replaceChildren();
  $('logs-foot').textContent = 'Carregando';
  $('logs').showModal();
  $('logs-body').focus();
  while (open === mine) {
    if (!document.hidden && $('logs-follow').checked || !mine.read) await readLogs();
    await new Promise(r => setTimeout(r, 3000));
  }
}
$('logs').onclose = () => { open = null; };
$('logs-close').onclick = () => $('logs').close();
$('logs-filter').oninput = drawLogs;
$('logs-follow').onchange = () => { if ($('logs-follow').checked) { $('logs-body').scrollTop = $('logs-body').scrollHeight; readLogs(); } };
// Subir a página para ler desliga o acompanhamento.
$('logs-body').addEventListener('wheel', e => { if (e.deltaY < 0) $('logs-follow').checked = false; }, { passive: true });
$('logs-body').addEventListener('touchmove', () => { const b = $('logs-body'); if (b.scrollHeight - b.scrollTop - b.clientHeight > 40) $('logs-follow').checked = false; }, { passive: true });

(async function tick() {
  if (!document.hidden && !busy) await load();
  setTimeout(tick, EVERY);
})();
document.addEventListener('visibilitychange', () => { if (!document.hidden && !busy) load(); });
