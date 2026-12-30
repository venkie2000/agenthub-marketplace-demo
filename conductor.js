(function(){
const API='https://agenthub-api-gaiw.onrender.com';
function esc(s){return String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
function renderConductor(){
 document.querySelectorAll('[data-view]').forEach(x=>x.classList.toggle('active',x.dataset.view==='conductor'));
 document.querySelector('#pageTitle').textContent='Agent Conductor';
 document.querySelector('#pageDesc').textContent='Coordinate published AgentHub agents through a LangGraph workflow.';
 document.querySelector('#crumb').textContent='Agent Conductor';
 document.querySelector('#view').innerHTML='<section class="panel" style="max-width:920px"><div class="eyebrow">LANGGRAPH ORCHESTRATION</div><h2 style="margin:8px 0">Run a multi-agent task</h2><p>Describe the outcome. The conductor plans, selects published agents, executes them and consolidates their results. This MVP uses sequential execution and read-only agent calls.</p><div class="field"><label>Task</label><textarea id="conductorTask" rows="5" placeholder="Example: Check whether our service is ready for production deployment."></textarea></div><div class="toolbar"><button class="btn" id="runConductor">▶ Run conductor</button><span class="muted">Read-only orchestration · no production changes</span></div><div id="conductorResult"></div></section>';
 document.querySelector('#runConductor').onclick=async()=>{
  const task=document.querySelector('#conductorTask').value.trim();if(!task){alert('Enter a task first');return}
  const button=document.querySelector('#runConductor'),out=document.querySelector('#conductorResult');button.disabled=true;button.textContent='Running…';out.innerHTML='<div class="result">Planning task and coordinating agents…</div>';
  try{
   const r=await fetch(API+'/api/v1/conductor/run',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({task})});
   const data=await r.json();if(!r.ok)throw Error(data.error||data.detail||'Conductor request failed');
   const steps=(data.plan||[]).map(x=>'<div class="listrow"><div><b>'+esc(x.agent_id)+'</b><div class="muted">'+esc(x.reason||'')+'</div></div><span class="badge">Planned</span></div>').join('');
   const results=(data.results||[]).map(x=>'<div class="card" style="margin:9px 0;cursor:default"><div class="listrow"><b>'+esc(x.agent_name||x.agent_id)+'</b><span class="badge">'+esc(x.status)+'</span></div><div class="result">'+esc(x.output||x.error||'No output')+'</div></div>').join('');
   out.innerHTML='<section class="section"><h3>Execution plan</h3>'+ (steps||'<p>No suitable published agents were selected.</p>') +'<h3 style="margin-top:18px">Agent results</h3>'+(results||'<p>No agent results returned.</p>')+'<h3 style="margin-top:18px">Summary</h3><div class="result">'+esc(data.summary||'No summary returned')+'</div></section>';
  }catch(e){out.innerHTML='<div class="result">'+esc(e.message)+'</div>'}
  finally{button.disabled=false;button.textContent='▶ Run conductor'}
 };
}
document.querySelectorAll('[data-view="conductor"]').forEach(x=>x.addEventListener('click',e=>{e.preventDefault();renderConductor()}));
})();
