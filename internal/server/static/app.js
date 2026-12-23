const $=i=>document.getElementById(i);
const el=(t,p={},...k)=>{const e=Object.assign(document.createElement(t),p);e.append(...k);return e};
const nf=(n,d)=>n.toLocaleString('pt-BR',{maximumFractionDigits:d,minimumFractionDigits:d});
const size=b=>b>=1e9?nf(b/1e9,1)+' GB':nf(b/1e6,0)+' MB';
const pct=v=>v==null?'...':nf(v,1)+'%';
const NAMES={start:'Iniciar',stop:'Parar',restart:'Reiniciar'};
let busy=null,seen='',okAt=null;
const show=m=>{$('err').textContent=m;$('err').hidden=!m};
async function call(path,opt){
  let r;try{r=await fetch(path,opt)}catch{throw Error('Sem conexão com a VPS. Confira se o Tailscale está ligado.')}
  if(!r.ok){let m='Erro '+r.status;try{m=(await r.json()).error||m}catch{}throw Error(m[0].toUpperCase()+m.slice(1)+'.')}
  return r;
}
function health(c){
  if(c.state!=='running')return[c.state==='restarting'?'wait':'off',{exited:'Parado',restarting:'Reiniciando',paused:'Pausado',created:'Criado',dead:'Com falha'}[c.state]||c.state];
  if(c.status.includes('unhealthy'))return['off','Com problema'];
  if(c.status.includes('starting'))return['wait','Iniciando'];
  return['ok','No ar'];
}
function draw(s){
  const h=s.host,m=(n,v,t,x)=>{const g=el('meter',{min:0,max:t||1,value:v||0,high:t*.85,optimum:0});g.setAttribute('aria-label',n);return el('div',{},el('dt',{textContent:n}),el('dd',{textContent:x}),g)};
  $('host').replaceChildren(m('CPU',h.cpu,100,pct(h.cpu)),m('Memória',h.memUsed,h.memTotal,`${size(h.memUsed)} de ${size(h.memTotal)}`),m('Disco',h.diskUsed,h.diskTotal,`${size(h.diskUsed)} de ${size(h.diskTotal)}`));
  const focus=document.activeElement?.dataset?.k;
  $('list').replaceChildren(...s.projects.map(p=>{
    const up=p.containers.filter(c=>c.state==='running').length,all=p.containers.length;
    const acts=up?['restart','stop']:['start'];if(up&&up<all)acts.unshift('start');
    return el('section',{className:'p'},
      el('div',{className:'top'},el('div',{},el('h2',{textContent:p.name}),el('span',{className:'mut',textContent:`${up} de ${all} no ar`})),
        el('div',{className:'acts'},...acts.map(a=>{const b=el('button',{textContent:busy===p.name+a?'Aguarde':NAMES[a],disabled:!!busy,className:a==='stop'?'bad':'',onclick:()=>act(p.name,a)});b.dataset.k=p.name+a;b.setAttribute('aria-label',NAMES[a]+' '+p.name);return b}))),
      ...p.containers.map(c=>{const[k,t]=health(c),b=el('button',{textContent:'Logs',onclick:()=>logs(p.name,c.name)});b.dataset.k='log'+c.name;b.setAttribute('aria-label','Logs de '+c.name);
        return el('div',{className:'c'},el('div',{},el('b',{textContent:c.name}),el('div',{className:'mut'},el('span',{className:k,textContent:t}),' · '+c.image)),el('span',{className:'n',textContent:c.state==='running'?'CPU '+pct(c.cpu):''}),el('span',{className:'n',textContent:c.state==='running'?'RAM '+size(c.mem):''}),b)}));
  }));
  if(!s.projects.length)$('list').textContent='Nenhum projeto Compose nesta máquina.';
  $('loose').textContent=s.loose?`${s.loose} container(s) fora do Compose não aparecem aqui.`:'';
  if(focus)[...document.querySelectorAll('[data-k]')].find(b=>b.dataset.k===focus)?.focus({preventScroll:true});
}
let state=null;
async function load(){
  try{state=await(await call('/api/state')).json();okAt=new Date;const j=JSON.stringify([state,busy]);if(j!==seen){seen=j;draw(state)}if(!busy&&loadErr){show('');loadErr=false}}
  catch(e){show(e.message);loadErr=true}
  $('when').textContent=okAt?'Atualizado às '+okAt.toLocaleTimeString('pt-BR'):'Sem dados';
}
let loadErr=false;
async function act(p,a){
  if(a!=='start'&&!confirm(`${NAMES[a]} ${p}?`+(p==='caddy'?' Todos os sites públicos saem do ar.':' O projeto fica fora do ar.')))return;
  busy=p+a;show('');draw(state);
  try{await call(`/api/projects/${encodeURIComponent(p)}/${a}`,{method:'POST',headers:{'X-Projerchestral':'1'}})}catch(e){show(e.message)}
  busy=null;seen='';await load();
}
let cur;
async function logs(p,c){cur=[p,c];$('dt').textContent=c;$('log').textContent='Carregando';if(!$('dlg').open)$('dlg').showModal();
  let t;try{t=await(await call(`/api/projects/${encodeURIComponent(p)}/logs/${encodeURIComponent(c)}`)).text()||'Sem logs.'}catch(e){t=e.message}
  if(cur[1]===c){$('log').textContent=t;$('log').scrollTop=$('log').scrollHeight}}
$('again').onclick=()=>logs(...cur);$('close').onclick=()=>$('dlg').close();
(async function tick(){if(!document.hidden&&!busy)await load();setTimeout(tick,5000)})();
document.addEventListener('visibilitychange',()=>{if(!document.hidden&&!busy)load()});
