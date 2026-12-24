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
// Um commit inteiro não cabe em botão. O nome completo continua na lista de versões.
const short = tag => /^[0-9a-f]{40}$/.test(tag) ? tag.slice(0, 7) : tag;
// build-2-b1c1c5b é a segunda montagem do GitHub, e não a versão que o programa diz ter.
const named = tag => { const m = tag.match(/^build-(\d+)-([0-9a-f]{7})$/); return m ? `Montagem ${m[1]}, do commit ${m[2]}` : `Versão ${short(tag)}`; };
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

// Cada estado tem um tipo, usado para a cor, e um texto direto.
function health(c) {
  const t = since(c.status);
  if (c.state === 'exited') {
    const code = c.status.match(/\((\d+)\)/)?.[1];
    // 137 e 143 são o normal de quem foi parado pelo Docker.
    return ['0', '137', '143', undefined].includes(code) ? ['off', 'Parado' + t, 'está parado'] : ['bad', 'Caiu' + t, 'caiu'];
  }
  if (c.state === 'restarting') return ['bad', 'Reiniciando sem parar', 'não para de reiniciar'];
  if (c.state === 'dead') return ['bad', 'Com falha', 'está com falha'];
  if (!running(c)) return ['off', { paused: 'Pausado', created: 'Nunca iniciado' }[c.state] || c.state, 'está parado'];
  if (c.status.includes('unhealthy')) return ['bad', 'Sem resposta', 'está sem resposta'];
  if (c.status.includes('starting')) return ['wait', 'Iniciando', 'está iniciando'];
  return ['ok', 'No ar' + t, 'está no ar'];
}
const RANK = ['ok', 'off', 'wait', 'bad'];
function projectHealth(p) {
  const worst = p.containers.map(health).reduce((a, b) => RANK.indexOf(b[0]) > RANK.indexOf(a[0]) ? b : a);
  const up = p.containers.filter(running).length, all = p.containers.length;
  if (worst[0] === 'off' && up) return ['wait', `${up} de ${all} no ar`, `está com ${up} de ${all} containers no ar`];
  return worst;
}

// ghcr.io/dono/app:1.2.0 vira "app 1.2.0". O nome completo fica na dica.
function image(name) {
  if (name.startsWith('sha256:')) return name.slice(7, 19);
  const [, repo, tag] = name.split('@')[0].match(/([^/:]+)(?::([^/]+))?$/) || [, name];
  return tag ? `${repo} ${short(tag)}` : repo;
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

const blocks = (cls = '') => el('span', { className: 'blocks ' + cls });
const width = n => Math.max(0, n * 9 - 3) + 'px'; // n blocos de 6 px, com 3 px de vão

const gauges = Object.fromEntries([['cpu', 'CPU'], ['mem', 'RAM'], ['disk', 'Disco']].map(([key, name]) => {
  const g = { fill: blocks(), value: el('b') };
  const track = blocks('track');
  track.append(g.fill);
  g.box = el('div', { className: 'gauge' }, name, track, g.value);
  $('host').append(g.box);
  return [key, g];
}));
function drawHost(h) {
  const set = (g, value, used) => {
    g.value.textContent = value;
    g.fill.style.width = width(used > 0 ? Math.max(1, Math.round(Math.min(1, used) * 8)) : 0);
    g.box.classList.toggle('hot', used >= .85);
  };
  const of = (a, b) => `${num(a / 1e9, 1)} de ${num(b / 1e9, 0)} GB`;
  set(gauges.cpu, pct(h.cpu), (h.cpu || 0) / 100);
  set(gauges.mem, of(h.memUsed, h.memTotal), h.memUsed / (h.memTotal || 1));
  set(gauges.disk, of(h.diskUsed, h.diskTotal), h.diskUsed / (h.diskTotal || 1));
}

/* ---------- Lista ---------- */

let state = null, busy = null, okAt = 0;
let versions = { of: '', info: null };
let job = { id: 0 };
let picked = null; // { project, name } do container aberto ao lado
const rows = new Map(); // chave -> linha, para só trocar o texto a cada leitura

function row(key, cls) {
  const r = { name: el('span', { className: 'name' }), state: el('span', { className: 'state' }), cpu: el('span', { className: 'n cpu' }), bar: blocks(), mem: el('span', { className: 'n mem' }) };
  r.box = el('button', { className: 'r ' + cls }, r.name, r.state, r.cpu, el('span', { className: 'bar-col' }, r.bar), r.mem);
  rows.set(key, r);
  return r;
}
function fill(r, cls, [kind, text], name, note, list, selected, scale) {
  const up = list.filter(running), mem = up.reduce((a, c) => a + c.mem, 0);
  const cpu = up.some(c => c.cpu == null) ? null : up.reduce((a, c) => a + c.cpu, 0);
  r.box.className = `r ${cls} ${kind}${selected ? ' sel' : ''}`;
  r.box.setAttribute('aria-pressed', selected);
  if (r.label !== name + note) { r.label = name + note; r.name.replaceChildren(name, ...note ? [el('small', { textContent: note })] : []); }
  r.state.textContent = (kind === 'bad' ? '! ' : '') + text;
  r.cpu.textContent = up.length ? pct(cpu) : '';
  r.mem.textContent = up.length ? size(mem) : '';
  r.bar.style.width = width(up.length ? Math.max(1, Math.round(mem / scale * 16)) : 0);
  r.box.setAttribute('aria-label', `${name}, ${text}` + (up.length ? `, CPU ${pct(cpu)}, memória ${size(mem)}` : ''));
}

function verdict(projects) {
  if (!projects.length) return 'Nenhum projeto ainda';
  const of = kind => projects.map(p => [p.name, projectHealth(p)]).filter(([, h]) => h[0] === kind);
  const [bad, wait, off] = ['bad', 'wait', 'off'].map(of);
  if (bad.length) return bad.length === 1 ? `${bad[0][0]} ${bad[0][1][2]}` : `${bad.length} projetos com problema`;
  if (wait.length) return wait.length === 1 ? `${wait[0][0]} ${wait[0][1][2]}` : `${wait.length} projetos incompletos`;
  if (off.length === projects.length) return 'Nenhum projeto no ar';
  if (off.length) return 'Tudo no ar, menos ' + (off.length === 1 ? off[0][0] : `${off.length} projetos`);
  return 'Tudo no ar';
}
const worstOf = p => p.containers.reduce((a, b) => RANK.indexOf(health(b)[0]) > RANK.indexOf(health(a)[0]) ? b : a);

function draw() {
  const { host, projects, loose } = state, all = projects.flatMap(p => p.containers);
  const rising = job.kind === 'create' && job.state === 'running' && !projects.some(p => projectHealth(p)[0] === 'bad');
  $('verdict').textContent = rising ? `Subindo ${job.project}` : verdict(projects);
  $('facts').textContent = projects.length ? `${all.filter(running).length} de ${plural(all.length, 'container', 'containers')} no ar. VPS ligada há ${duration(host.uptime)}.` : 'Suba um projeto com docker compose na VPS e ele aparece aqui.';

  const current = projects.find(p => p.name === picked?.project)?.containers.some(c => c.name === picked.name);
  if (!current) {
    const p = projects.find(x => projectHealth(x)[0] === 'bad') || projects[0];
    pick(p && { project: p.name, name: worstOf(p).name });
  }
  const scale = Math.max(1, ...projects.map(p => p.containers.filter(running).reduce((a, c) => a + c.mem, 0)));
  const seen = [];
  const use = (key, cls, project, name) => {
    const r = rows.get(key) || row(key, cls);
    r.box.onclick = () => { pick({ project, name }); draw(); openDetail(); };
    seen.push(key);
    return r;
  };
  for (const p of projects) {
    const many = p.containers.length > 1, mine = picked?.project === p.name;
    fill(use(p.name, '', p.name, worstOf(p).name), '', projectHealth(p), p.name, many ? `${p.containers.length} containers` : '', p.containers, mine && !many, scale);
    if (many) for (const c of p.containers) fill(use(p.name + '/' + c.name, 'sub', p.name, c.name), 'sub', health(c), c.name, '', [c], mine && picked.name === c.name, scale);
  }
  for (const key of rows.keys()) if (!seen.includes(key)) rows.delete(key);
  const boxes = seen.map(key => rows.get(key).box), box = $('rows');
  if (boxes.length !== box.children.length || boxes.some((b, i) => b !== box.children[i])) box.replaceChildren(...boxes);
  $('loose').hidden = !loose;
  $('loose').textContent = `${plural(loose, 'container criado', 'containers criados')} fora do Compose não ${loose === 1 ? 'aparece' : 'aparecem'} aqui.`;
  drawDetail();
}

/* ---------- Projeto selecionado ---------- */

let shape = '';
function drawDetail() {
  const p = state.projects.find(x => x.name === picked?.project);
  $('detail').hidden = !p;
  if (!p) return drawNew();
  const c = p.containers.find(x => x.name === picked.name);
  $('d-info').textContent = `${image(c.image)}, ${health(c)[1].toLowerCase()}`;
  $('d-info').title = c.image;
  const up = p.containers.filter(running).length;
  const actions = !up ? ['start'] : up < p.containers.length ? ['start', 'restart', 'stop'] : ['restart', 'stop'];
  drawNew();
  drawVersion(p.name);
  const v = versions.of === p.name ? versions.info : null, fresh = v?.groups.find(g => g.newer);
  const next = JSON.stringify([picked, actions, busy, p.containers.map(x => x.name), v]);
  if (next === shape) return;
  shape = next;
  $('d-name').textContent = p.name;
  const focused = document.activeElement?.closest('#d-acts, #d-tabs') ? document.activeElement.dataset.key : null;
  const button = (key, text, props) => { const b = el('button', { textContent: text, ...props }); b.dataset.key = key; return b; };
  const publish = v?.groups.length ? [button('publish', fresh ? `Publicar ${short(fresh.newer)}` : 'Trocar versão', { className: fresh ? 'main-btn' : '', disabled: !!busy, onclick: () => choose(p.name, v) })] : [];
  $('d-acts').replaceChildren(...fresh ? publish : [], ...actions.map((a, i) => button(a, busy?.project === p.name && busy.action === a ? VERBS[a].doing : VERBS[a].label, { className: i || fresh ? '' : 'main-btn', disabled: !!busy, onclick: () => act(p.name, a) })), ...fresh ? [] : publish);
  if (v?.env) $('d-acts').append(button('vars', 'Variáveis', { disabled: !!busy, onclick: () => editVars(p.name, v) }));
  if (v?.created) $('d-acts').append(button('remove', 'Remover', { disabled: !!busy, onclick: () => remove(p.name, v) }));
  $('d-tabs').replaceChildren(...p.containers.length > 1 ? p.containers.map(x => {
    const b = button('tab ' + x.name, x.name, { onclick: () => { pick({ project: p.name, name: x.name }); draw(); } });
    b.setAttribute('aria-pressed', x.name === picked.name);
    return b;
  }) : []);
  if (focused) document.querySelector(`#detail [data-key="${CSS.escape(focused)}"]`)?.focus({ preventScroll: true });
}

/* ---------- Versões ---------- */

async function readVersions(project) {
  if (versions.of !== project) versions = { of: project, info: null };
  try {
    const info = await (await call(api(project, 'versions'))).json();
    if (versions.of !== project) return;
    versions.info = info;
  } catch { return; } // sem a lista, o resto do painel continua valendo
  if (state) drawDetail();
}
function drawVersion(project) {
  const v = versions.of === project ? versions.info : null, line = $('d-version');
  line.hidden = !v;
  const link = $('d-url').firstChild;
  $('d-url').hidden = !v?.url;
  if (v?.url && link.textContent !== v.url) { link.href = v.url; link.textContent = v.url; }
  if (v) {
    const failed = v.groups.find(g => g.error);
    line.textContent = v.reason ? `Publicação desligada: ${v.reason}.` : v.groups.map(g => named(g.tag)).join(' e ') + (failed ? `. Não consegui ver as novas: ${failed.error}.` : v.groups.some(g => g.newer) ? '. Há uma mais nova.' : ', a mais nova.');
  }
  drawAuto(project, v);
  const mine = job.id && ['publish', 'env', 'sync'].includes(job.kind) && job.project === project && !job.closed;
  $('d-job').hidden = !mine;
  if (mine) {
    $('d-job').className = 'job ' + job.state;
    if ($('job-text').textContent !== job.message) $('job-text').textContent = job.message;
    if ($('job-out').textContent !== job.output) $('job-out').textContent = job.output;
  }
}
function choose(project, info) {
  let group = info.groups.find(g => g.newer) || info.groups[0];
  const chosen = () => $('pub-other').value.trim() || $('pub-list').querySelector(':checked')?.value || '';
  const label = () => {
    const to = chosen(), ok = /^\w[\w.-]{0,127}$/.test(to) && to !== group.tag;
    $('pub-yes').textContent = to ? `Publicar ${to}` : 'Publicar';
    $('pub-yes').disabled = !ok;
  };
  const fill = () => {
    const names = group.repos.map(r => r.split('/').pop());
    $('pub-text').textContent = `${names.length > 1 ? 'Imagens' : 'Imagem'} ${names.join(', ')}, hoje na ${group.tag}.`;
    const tags = [...group.tags];
    for (const t of [group.previous, group.tag]) if (t && !tags.includes(t)) tags.push(t);
    $('pub-list').replaceChildren(...tags.map(t => el('label', {},
      el('input', { type: 'radio', name: 'tag', value: t, disabled: t === group.tag, checked: t === group.newer, onchange: () => { $('pub-other').value = ''; label(); } }), t,
      el('small', { textContent: t === group.tag ? 'no ar' : t === group.previous ? 'anterior' : '' }))));
    $('pub-note').textContent = `O projeto reinicia. Se a nova não subir, a ${group.tag} volta sozinha. Mudanças feitas no banco de dados não são desfeitas.`;
    label();
  };
  $('pub-title').textContent = `Publicar ${project}`;
  $('pub-group-box').hidden = info.groups.length < 2;
  $('pub-group').replaceChildren(...info.groups.map((g, i) => el('option', { value: i, textContent: g.repos.map(r => r.split('/').pop()).join(', ') + ' ' + g.tag, selected: g === group })));
  $('pub-group').onchange = () => { group = info.groups[$('pub-group').value]; fill(); };
  $('pub-other').value = '';
  $('pub-other').oninput = label;
  fill();
  const box = $('pub');
  box.returnValue = '';
  box.onclose = () => { if (box.returnValue === 'yes') publish(project, group, chosen()); };
  box.showModal();
}
async function publish(project, group, to) {
  if (busy) return;
  busy = { project, action: 'publish' };
  draw();
  try {
    job = await (await call(api(project, 'publish'), { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ owner: group.owner, from: group.tag, to }) })).json();
  } catch (e) {
    busy = null;
    draw();
    readVersions(project);
    return toast(e.message);
  }
  draw();
  follow();
}
// A publicação roda na VPS. Fechar ou recarregar a página não a interrompe.
async function follow() {
  const created = job.kind === 'create' && job.project;
  while (job.state === 'running') {
    await new Promise(r => setTimeout(r, 1200));
    try { job = await (await call('/api/job')).json(); } catch { /* tenta de novo */ }
    if (state) drawDetail();
  }
  busy = null;
  await load();
  if (created && job.state === 'ok') {
    $('new-form').reset();
    clearImport();
    if (state.projects.some(p => p.name === created)) { pick({ project: created, name: worstOf(state.projects.find(p => p.name === created)).name }); draw(); }
  }
  if (versions.of === job.project) readVersions(job.project);
  readLogs();
}
(async () => {
  try { job = await (await call('/api/job')).json(); } catch { return; }
  if (job.state !== 'running') { job.closed = true; return; }
  busy = { project: job.project, action: 'publish' };
  if (state) draw();
  drawNew();
  follow();
})();

// O deploy automático começa na VPS, sem ninguém clicar.
async function watchJob() {
  let now;
  try { now = await (await call('/api/job')).json(); } catch { return; }
  if (busy || now.id === job.id) return;
  job = now;
  if (job.state === 'running') { busy = { project: job.project, action: 'publish' }; follow(); }
  else if (versions.of === job.project) readVersions(job.project);
}

/* ---------- Deploy automático ---------- */

function drawAuto(project, v) {
  const group = v?.groups.find(g => !g.error) || v?.groups[0], box = $('d-auto').firstChild, a = v?.auto;
  $('d-auto').hidden = !group;
  $('d-drift').hidden = !v?.drifted;
  $('d-sync').disabled = !!busy;
  $('d-sync').onclick = () => sync(project);
  if (!group) return;
  box.checked = a.on;
  box.disabled = !!busy;
  $('d-auto').className = 'check' + (a.failed || a.error ? ' bad' : '');
  const at = a.checked ? ` Última consulta às ${new Date(a.checked).toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' })}.` : '';
  $('d-auto-text').textContent = !a.on ? 'Desligado. Versões novas esperam você publicar.' : a.failed ? `A ${short(a.failed)} não subiu e não será tentada de novo. ${a.message}` : a.error ? `Não consegui ver as versões: ${a.error}.` : 'Olha o GitHub a cada minuto.' + at;
  box.onchange = async () => {
    const on = box.checked;
    box.disabled = true;
    try { await call(api(project, 'auto'), { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ on, repo: group.repos[0] }) }); }
    catch (e) { box.checked = !on; toast(e.message); }
    box.disabled = false;
    readVersions(project);
  };
}
async function sync(project) {
  if (busy || !await ask(`Atualizar ${project}?`, 'O painel relê o arquivo do repositório e reinicia o que mudou. Se não subir, o anterior volta.', 'Atualizar')) return;
  busy = { project, action: 'publish' };
  draw();
  try { job = await (await call(api(project, 'sync'), { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: '{}' })).json(); }
  catch (e) { busy = null; draw(); return toast(e.message); }
  draw();
  follow();
}

/* ---------- Variáveis e remoção ---------- */

const KEPT = '••••••';
async function send(project, action, body, dialog, err) {
  if (busy) { err.textContent = 'Outra ação está em andamento.'; return; }
  busy = { project, action: 'publish' };
  try {
    job = await (await call(api(project, action), { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify(body) })).json();
  } catch (e) {
    busy = null;
    err.textContent = e.message;
    return;
  }
  dialog.close();
  draw();
  follow();
}
function editVars(project, info) {
  const g = $('vars-form');
  $('vars-title').textContent = `Variáveis de ${project}`;
  $('vars-err').textContent = '';
  g.elements.env.value = info.env.map(k => `${k}=${KEPT}\n`).join('');
  g.onsubmit = e => { e.preventDefault(); send(project, 'env', { env: g.elements.env.value }, $('vars'), $('vars-err')); };
  $('vars').showModal();
}
// O texto pode ter senhas, então não fica na página depois de fechar.
$('vars').onclose = () => $('vars-form').reset();
$('vars-no').onclick = () => $('vars').close();
function remove(project, info) {
  const g = $('del-form'), { data, name } = g.elements;
  g.reset();
  $('del-title').textContent = `Remover ${project}?`;
  $('del-text').textContent = 'Apaga o container, as imagens, as variáveis e o endereço.' + (info.data ? ' Os dados ficam guardados, a menos que você marque abaixo.' : '');
  $('del-err').textContent = '';
  $('del-data').hidden = !info.data;
  const check = () => { $('del-name').hidden = !data.checked; $('del-yes').disabled = data.checked && name.value.trim() !== project; };
  data.onchange = name.oninput = check;
  check();
  g.onsubmit = e => { e.preventDefault(); send(project, 'remove', { data: data.checked }, $('del'), $('del-err')); };
  $('del').showModal();
  $('del-no').focus();
}
$('del-no').onclick = () => $('del').close();

/* ---------- Novo projeto ---------- */

const form = $('new-form'), f = form.elements;
const imp = $('imp-form'), g = imp.elements;
let options = {};
(async () => {
  try { options = await (await call('/api/options')).json(); } catch { return; }
  $('add').hidden = !options.create;
  for (const r of [...f.access, ...g.access]) if (r.value !== 'none' && !options[r.value]) { r.disabled = true; r.nextSibling.textContent += ' (não configurado)'; }
  access();
})();
function access() {
  for (const e of [f, g]) if (!e.access.value) [...e.access].find(r => !r.disabled).checked = true;
  const a = f.access.value;
  $('new-domain').hidden = !(f.domain.required = a === 'public');
  $('new-port').hidden = !(f.port.required = a !== 'none');
}
for (const r of f.access) r.onchange = access;
let lastForm = 'imp'; // de qual formulário veio o último cadastro
const openNew = () => { access(); $('new-err').textContent = ''; $('new').showModal(); };
$('add').onclick = openImport;
$('new-fix').onclick = () => lastForm === 'imp' ? openImport() : openNew();
$('new-no').onclick = () => $('new').close();
$('new-close').onclick = () => { job.closed = true; drawNew(); };
// Preencher a imagem já traz as versões e sugere o nome.
f.image.onchange = async () => {
  const m = f.image.value.trim().replace(/^https?:\/\//, '').toLowerCase().match(/^([^:]+)(?::(.+))?$/);
  if (!m) return;
  const image = f.image.value = m[1];
  if (m[2]) f.tag.value = m[2];
  f.name.value ||= image.split('/').pop().replace(/[^a-z0-9_-]/g, '-');
  $('new-hint').textContent = 'Procurando versões';
  try {
    const tags = await (await call('/api/tags?image=' + encodeURIComponent(image))).json();
    if (f.image.value !== image) return;
    $('new-tags').replaceChildren(...tags.map(t => el('option', { value: t })));
    if (!m[2]) f.tag.value = tags[0] || '';
    $('new-hint').textContent = tags.length ? `Mais nova: ${tags[0]}.` : 'Nenhuma versão numerada. Digite a que quer usar.';
  } catch (e) { if (f.image.value === image) $('new-hint').textContent = e.message; }
};
form.onsubmit = async e => {
  e.preventDefault();
  if (busy) { $('new-err').textContent = 'Outra ação está em andamento.'; return; }
  const v = Object.fromEntries(new FormData(form)), text = k => v[k].trim();
  lastForm = 'new';
  busy = { project: text('name'), action: 'publish' };
  $('new-yes').disabled = true;
  try {
    job = await (await call('/api/projects', { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ name: text('name'), image: text('image'), tag: text('tag'), access: v.access, domain: v.access === 'public' ? text('domain') : '', port: v.access === 'none' ? 0 : +v.port, data: text('data'), memory: +v.memory, env: v.env }) })).json();
    $('new').close();
    draw();
    follow();
  } catch (err) {
    busy = null;
    $('new-err').textContent = err.message;
  }
  $('new-yes').disabled = false;
};
function drawNew() {
  const on = ['create', 'remove'].includes(job.kind) && !job.closed;
  $('new-job').hidden = !on;
  if (!on) return;
  $('new-job').className = 'job ' + job.state;
  const text = job.message + (job.state === 'running' && job.message.startsWith('Baixando') ? '. Pode levar alguns minutos.' : '');
  if ($('new-text').textContent !== text) $('new-text').textContent = text;
  if ($('new-out').textContent !== job.output) $('new-out').textContent = job.output;
  $('new-fix').hidden = job.kind !== 'create' || job.state !== 'failed' || !(lastForm === 'imp' ? g.name.value : f.image.value);
  $('new-close').hidden = job.state === 'running';
}

/* ---------- Trazer do GitHub ---------- */

let src = null, setup = null, asked = 0;
const chosen = () => [...$('imp-services').querySelectorAll(':checked')].map(i => i.value);
async function openImport() {
  access();
  $('imp-err').textContent = '';
  drawImport();
  $('imp').showModal();
  if (!src) g.repo.focus();
  if (src && !setup?.tags.length) readSetup();
  readAccess();
}
// Avisa com antecedência: com o token vencido, o deploy automático para sem ninguém clicar.
const daysLeft = t => Math.ceil((new Date(t.until) - Date.now()) / 864e5);
const expired = t => t.expired || !!t.until && new Date(t.until) <= Date.now();
const day = t => new Date(t.until).toLocaleDateString('pt-BR');
const validity = t => !t.on ? 'não liberado' : expired(t) ? 'venceu, cole outro' : !t.checked ? 'já liberado' : t.until ? `já liberado, vence em ${day(t)}` : 'já liberado, não vence';
function drawTokens(tokens) {
  const lines = [['repos', 'repositórios', 'o painel não lê repositórios privados'], ['images', 'imagens', 'o painel não baixa imagens privadas, e o deploy automático delas para']].flatMap(([key, name, effect]) => {
    const t = tokens[key];
    if (!t.on) return [];
    if (expired(t)) return `O token de ${name} venceu: ${effect}.`;
    if (!t.until || daysLeft(t) > 14) return [];
    return `O token de ${name} vence em ${plural(daysLeft(t), 'dia', 'dias')}, em ${day(t)}. Depois disso, ${effect}.`;
  });
  $('tokens').hidden = !lines.length;
  if ($('tokens-text').textContent !== lines.join(' ')) $('tokens-text').textContent = lines.join(' ');
}
(async function tick() {
  if (!document.hidden) try { drawTokens(await (await call('/api/github/tokens')).json()); } catch { /* tenta na próxima */ }
  setTimeout(tick, 36e5);
})();
async function readAccess() {
  try {
    const a = await (await call('/api/github')).json();
    $('imp-repos').replaceChildren(...a.repos.map(r => el('option', { value: r.full_name })));
    drawTokens(a.tokens);
    $('gh-repos').textContent = validity(a.tokens.repos);
    $('gh-images').textContent = validity(a.tokens.images);
    if (a.error) $('gh-msg').textContent = a.error[0].toUpperCase() + a.error.slice(1) + '.';
  } catch { /* o campo continua valendo sem a lista */ }
}
function clearImport() {
  imp.reset();
  src = setup = null;
  $('imp-body').hidden = true;
  $('imp-grant').hidden = true;
  $('imp-why').textContent = '';
  $('imp-hint').textContent = '';
}
async function readRepo(file = '') {
  const repo = g.repo.value.trim(), mine = ++asked;
  if (!repo) return g.repo.focus();
  $('imp-hint').className = 'hint';
  $('imp-hint').textContent = 'Lendo o repositório';
  $('imp-grant').hidden = true;
  $('imp-read').disabled = true;
  $('imp-yes').disabled = true;
  try {
    const s = await (await call(`/api/github/source?repo=${encodeURIComponent(repo)}&file=${encodeURIComponent(file)}`)).json();
    if (mine !== asked) return;
    if (src?.repo !== s.repo) { g.env.value = ''; g.name.value = s.repo.split('/')[1].toLowerCase().replace(/[^a-z0-9_-]/g, '-').replace(/^[_-]+/, '').slice(0, 40); }
    // Troca o palpite anterior, mas não o que a pessoa digitou.
    const folder = x => x?.services[0]?.data || '';
    if (g.data.value.trim() === folder(src)) g.data.value = folder(s);
    src = s;
    setup = null;
    g.repo.value = s.repo;
    $('imp-hint').textContent = '';
    g.file.replaceChildren(...s.files.map(x => el('option', { value: x, textContent: x, selected: x === s.file })));
    const guess = s.profiles.find(p => /^prod/.test(p)) || s.profiles.find(p => !/dev|test|local/.test(p)) || s.profiles[0];
    g.profile.replaceChildren(...s.profiles.map(p => el('option', { value: p, textContent: p, selected: p === guess })));
    if (s.error) { $('imp-hint').className = 'hint bad'; $('imp-hint').textContent = s.error[0].toUpperCase() + s.error.slice(1) + '.'; }
    drawServices();
  } catch (e) {
    if (mine !== asked) return;
    src = null;
    $('imp-hint').className = 'hint bad';
    $('imp-hint').textContent = e.message;
    $('imp-grant').hidden = !e.message.includes('Acesso ao GitHub');
    drawImport();
  } finally { $('imp-read').disabled = false; }
}
function drawServices() {
  const list = src.services.filter(s => !s.profiles.length || s.profiles.includes(g.profile.value));
  $('imp-services').replaceChildren(...list.map(s => {
    const what = s.blocked ? `Fica de fora: ${s.blocked}.` : s.build ? 'Montado pelo GitHub' : s.image + (s.follows ? ', do projeto' : '');
    return el('label', {}, el('input', { type: 'checkbox', value: s.name, checked: !s.blocked, disabled: !!s.blocked, onchange: pickServices }), el('span', {}, s.name, el('small', { textContent: what })));
  }));
  pickServices();
}
function pickServices() {
  const names = chosen(), list = src.services.filter(s => names.includes(s.name));
  // Troca a lista de variáveis sem perder o que já foi digitado.
  const typed = new Map();
  for (const l of g.env.value.split('\n')) { const m = l.match(/^\s*(?!#)([^=]+?)\s*=(.*)$/); if (m) typed.set(m[1], m[2]); }
  const lines = [], done = new Set();
  for (const v of list.flatMap(s => s.vars).sort((a, b) => a.optional - b.optional)) {
    if (done.has(v.name)) continue;
    done.add(v.name);
    lines.push(typed.has(v.name) ? `${v.name}=${typed.get(v.name)}` : v.optional ? `# ${v.name}=` : `${v.name}=`);
  }
  for (const [k, v] of typed) if (!done.has(k) && v) lines.push(`${k}=${v}`);
  g.env.value = lines.join('\n');
  // Quem tem porta conhecida e não é banco costuma ser quem responde.
  const before = g.service.value, score = s => (s.port ? 2 : 0) + (/web|front|site|app/.test(s.name) ? 4 : /api|server/.test(s.name) ? 1 : 0) - (/postgres|mysql|maria|redis|mongo/.test(s.image) ? 9 : 0);
  const best = names.includes(before) ? before : [...list].sort((a, b) => score(b) - score(a))[0]?.name;
  g.service.replaceChildren(...list.map(s => el('option', { value: s.name, textContent: s.name, selected: s.name === best })));
  if (best !== before || !g.port.value) g.port.value = list.find(s => s.name === best)?.port || '';
  setup = null;
  readSetup();
}
let setupTimer;
async function readSetup() {
  clearTimeout(setupTimer);
  const mine = ++asked, services = chosen();
  drawImport();
  if (!src || src.error || !services.length) return;
  try {
    const s = await (await call('/api/github/setup', { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ repo: src.repo, file: src.file, services, releases: !!g.releases.value }) })).json();
    if (mine !== asked) return;
    const old = g.tag.value;
    setup = s;
    g.tag.replaceChildren(...s.tags.map((t, i) => el('option', { value: t, textContent: t + (i ? '' : ', a mais nova'), selected: t === old })));
  } catch (e) { if (mine === asked) $('imp-err').textContent = e.message; }
  drawImport();
  // Enquanto o GitHub monta a primeira imagem, continua olhando.
  if ($('imp').open && setup?.images.length && !setup.tags.length) setupTimer = setTimeout(readSetup, 10000);
}
function drawImport() {
  $('imp-body').hidden = !src;
  $('imp-why').textContent = '';
  if (!src) { $('imp-yes').disabled = true; return; }
  $('imp-rest').hidden = !!src.error;
  $('imp-profile').hidden = !src.profiles.length;
  $('imp-data').hidden = /\.ya?ml$/.test(src.file);
  $('imp-branch').textContent = `A cada push na ${src.branch}`;
  const none = setup && !setup.images.length, ready = none || !!setup?.tags.length, flow = setup?.workflow && !ready;
  $('imp-setup').hidden = !!none || !chosen().length;
  $('imp-flow').hidden = !flow || setup.installed;
  $('imp-tag').hidden = $('imp-auto').hidden = !ready || !!none;
  $('imp-unlock').hidden = ready || !setup?.error;
  const building = flow && setup.installed;
  $('imp-runs').hidden = !building;
  $('imp-runs').firstChild.href = `https://github.com/${src.repo}/actions`;
  if (setup?.url) $('imp-open').href = setup.url;
  $('imp-status').textContent = !setup ? 'Procurando as imagens' : ready ? `${setup.images.length > 1 ? 'Imagens prontas' : 'Imagem pronta'} no GitHub.`
    : flow && !setup.installed ? 'Falta ensinar o GitHub a montar a imagem. Abra o arquivo pronto, confirme em Commit changes e volte aqui. A tela segue sozinha quando a imagem ficar pronta. Se o build terminar e nada mudar, a imagem é privada: libere a leitura abaixo.'
    : building ? 'O GitHub já tem o arquivo e está montando a imagem. Leva alguns minutos, e a tela segue sozinha.' + (setup.error ? ' Se a montagem terminar e nada mudar, a imagem é privada: libere a leitura abaixo.' : '')
    : setup.error ? `${setup.error[0].toUpperCase()}${setup.error.slice(1)}. Continuo olhando.` : 'O GitHub ainda não montou nenhuma versão. Continuo olhando.';
  const a = g.access.value;
  $('imp-domain').hidden = !(g.domain.required = a === 'public');
  $('imp-door').hidden = !(g.port.required = a !== 'none');
  $('imp-yes').disabled = !!src.error || !ready || !chosen().length;
  $('imp-why').textContent = src.error ? '' : !chosen().length ? 'Escolha pelo menos um container.' : !ready ? 'O botão libera quando a imagem ficar pronta no GitHub.' : '';
}
g.repo.onchange = () => { if (g.repo.value.trim() !== src?.repo) readRepo(); };
g.repo.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); readRepo(); } };
$('imp-read').onclick = () => readRepo();
g.file.onchange = () => readRepo(g.file.value);
g.profile.onchange = drawServices;
g.service.onchange = () => { g.port.value = src.services.find(s => s.name === g.service.value)?.port || ''; };
for (const r of g.releases) r.onchange = readSetup;
for (const r of g.access) r.onchange = drawImport;
$('imp-copy').onclick = async () => { try { await navigator.clipboard.writeText(setup.workflow); toast('Copiado. O caminho é .github/workflows/projerchestral.yml'); } catch { toast('O navegador não deixou copiar.'); } };
$('imp-no').onclick = () => $('imp').close();
$('imp').onclose = () => clearTimeout(setupTimer);
$('imp-image').onclick = () => { $('imp').close(); openNew(); };
$('tokens-open').onclick = $('imp-access').onclick = $('imp-unlock').onclick = $('imp-grant').firstChild.onclick = () => { $('gh-form').reset(); $('gh-msg').textContent = ''; readAccess(); $('gh').showModal(); };
$('gh-no').onclick = () => $('gh').close();
$('gh').onclose = () => { $('gh-form').reset(); if (src) readSetup(); else if (!$('imp-grant').hidden) readRepo(); };
$('gh-form').onsubmit = async e => {
  e.preventDefault();
  $('gh-yes').disabled = true;
  $('gh-msg').className = 'hint';
  $('gh-msg').textContent = 'Conferindo com o GitHub';
  try {
    await call('/api/github/token', { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ token: $('gh-form').elements.token.value }) });
    $('gh-form').reset();
    $('gh-msg').textContent = 'Guardado.';
    readAccess();
  } catch (err) { $('gh-msg').className = 'hint bad'; $('gh-msg').textContent = err.message; }
  $('gh-yes').disabled = false;
};
imp.onsubmit = async e => {
  e.preventDefault();
  if (busy) { $('imp-err').textContent = 'Outra ação está em andamento.'; return; }
  const a = g.access.value, name = g.name.value.trim();
  lastForm = 'imp';
  busy = { project: name, action: 'publish' };
  $('imp-err').textContent = '';
  $('imp-yes').disabled = true;
  try {
    job = await (await call('/api/import', { method: 'POST', headers: { 'X-Projerchestral': '1' }, body: JSON.stringify({ repo: src.repo, file: src.file, services: chosen(), profile: g.profile.value, service: a === 'none' ? '' : g.service.value, name, tag: g.tag.value, access: a, domain: a === 'public' ? g.domain.value.trim() : '', port: a === 'none' ? 0 : +g.port.value, data: $('imp-data').hidden ? '' : g.data.value.trim(), memory: +g.memory.value, env: g.env.value, auto: g.auto.checked }) })).json();
    $('imp').close();
    draw();
    follow();
  } catch (err) {
    busy = null;
    $('imp-err').textContent = err.message;
  }
  $('imp-yes').disabled = false;
};

// Em tela estreita o projeto abre por cima da lista, e o voltar do celular fecha.
const narrow = matchMedia('(max-width:900px)');
function openDetail() {
  if (!narrow.matches || document.body.classList.contains('open')) return;
  document.body.classList.add('open');
  history.pushState({ open: true }, '');
  readLogs();
  $('back').focus();
}
$('back').onclick = () => history.back();
addEventListener('popstate', () => {
  document.body.classList.remove('open');
  document.querySelector('#rows .sel')?.focus();
});

/* ---------- Logs ---------- */

let raw = '';
function pick(to) {
  if (to?.project === picked?.project && to?.name === picked?.name) return;
  const other = to?.project !== picked?.project;
  picked = to || null;
  raw = '';
  $('filter').value = '';
  $('follow').checked = true;
  $('log').replaceChildren();
  $('log-foot').textContent = 'Carregando';
  if (picked) readLogs();
  if (other && to) readVersions(to.project);
}
function drawLogs() {
  const body = $('log'), want = $('filter').value.trim().toLowerCase();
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
  $('log-foot').textContent = want ? `${plural(lines.length, 'linha', 'linhas')} de ${all.length} com "${want}"` : all.length ? `Últimas ${plural(all.length, 'linha', 'linhas')}` : 'Este container ainda não escreveu nada.';
  body.scrollTop = $('follow').checked ? body.scrollHeight : top;
}
async function readLogs() {
  const mine = picked;
  if (!mine) return;
  try {
    const text = await (await call(api(mine.project, 'logs/' + encodeURIComponent(mine.name)))).text();
    if (picked !== mine || (text === raw && mine.read)) return;
    raw = text;
    mine.read = true;
    drawLogs();
  } catch (e) { if (picked === mine) $('log-foot').textContent = e.message; }
}
$('filter').oninput = drawLogs;
$('follow').onchange = () => { if ($('follow').checked) { $('log').scrollTop = $('log').scrollHeight; readLogs(); } };
// Subir a página para ler desliga o acompanhamento.
$('log').addEventListener('wheel', e => { if (e.deltaY < 0) $('follow').checked = false; }, { passive: true });
$('log').addEventListener('touchmove', () => { const b = $('log'); if (b.scrollHeight - b.scrollTop - b.clientHeight > 40) $('follow').checked = false; }, { passive: true });
(async function tick() {
  const visible = !narrow.matches || document.body.classList.contains('open');
  if (!document.hidden && visible && $('follow').checked) await readLogs();
  setTimeout(tick, 3000);
})();

/* ---------- Ações ---------- */

function ask(title, text, yes) {
  return new Promise(done => {
    const d = $('ask');
    $('ask-title').textContent = title;
    $('ask-text').textContent = text;
    $('ask-yes').textContent = yes;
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
    if (!await ask(`${v.label} ${project}?`, effect + (action === 'stop' ? ' até você iniciar de novo.' : ' por alguns segundos.'), v.label)) return;
  }
  busy = { project, action };
  draw();
  let result = `${project} ${v.done}`;
  try { await call(api(project, action), { method: 'POST', headers: { 'X-Projerchestral': '1' } }); }
  catch (e) { result = e.message; }
  busy = null;
  await load();
  draw();
  readLogs();
  toast(result);
}

/* ---------- Leitura periódica ---------- */

function connection(message) {
  document.body.classList.toggle('stale', !!message && !!state);
  $('err').hidden = !message;
  $('err').textContent = message ? message + (okAt ? ` Dados das ${new Date(okAt).toLocaleTimeString('pt-BR')}.` : '') : '';
  if (message && !state) $('verdict').textContent = 'Sem dados da VPS';
}
async function load() {
  try { state = await (await call('/api/state')).json(); }
  catch (e) { return connection(e.message); }
  okAt = Date.now();
  drawHost(state.host);
  draw();
  connection('');
}
(async function tick() {
  if (!document.hidden && (!busy || busy.action === 'publish')) { await load(); if (!busy) await watchJob(); }
  setTimeout(tick, EVERY);
})();
document.addEventListener('visibilitychange', () => { if (!document.hidden && !busy) load(); });
