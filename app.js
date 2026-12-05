(function () {
  'use strict';
  const $ = id => document.getElementById(id);
  const all = selector => Array.from(document.querySelectorAll(selector));
  const escape = value => String(value).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  let key = initialKey(), entries = [], preview = [], source = 'paste', pending = '';
  const endpoint = '/v0/management/plugins/cpa-plugin-desensitize/action';
  function panelValue(name) {
    try {
      const raw = localStorage.getItem(name);
      const prefix = /^enc::v([12])::/.exec(raw);
      if (!prefix) return JSON.parse(raw);
      const scopes = {1:[location.host+'|'+navigator.userAgent],2:[location.host,'v2|'+location.host]}[prefix[1]];
      const bytes = Uint8Array.from(atob(raw.slice(prefix[0].length)), c => c.charCodeAt(0));
      for (const scope of scopes) {
        const secret = new TextEncoder().encode('cli-proxy-api-webui::secure-storage|'+scope);
        const decoded = bytes.map((byte,i) => byte ^ secret[i % secret.length]);
        try { return JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(decoded)); } catch(_) {}
      }
    } catch(_) {}
    return null;
  }
  function initialKey() {
    if (new URL(location.href).pathname.includes('/api/v1/plugin-host/')) return null;
    const saved = panelValue('cli-proxy-auth')?.state?.managementKey;
    if (typeof saved === 'string' && saved.trim()) return saved.trim();
  }
  function notice(text) { const el=document.createElement('div'); el.className='toast'; el.textContent=text; $('toast-region').appendChild(el); setTimeout(()=>el.remove(),5000); }
  async function request(url, method, data) {
    if (!key && key !== null) throw Error('未找到面板管理密钥，请从 CPA 管理面板打开此页');
    const headers = key === null ? {} : {'Authorization':'Bearer '+key};
    headers['Content-Type']='application/json';
    const res=await fetch(url,{method,headers,body:JSON.stringify(data)});
    if (res.status===401 || res.status===403) { key=''; notice('管理密钥无效，请重新登录 CPA 面板'); }
    if (!res.ok) throw Error('操作失败（HTTP '+res.status+'）');
    return res.json();
  }
  async function action(action, data={}) {
    const result=await request(endpoint,'POST',{action,...data});
    if (result.backup_failed) notice('本地已保存，自动备份失败');
    return result.result;
  }
  function run(fn) { return Promise.resolve().then(fn).catch(err=>notice(err.message)); }
  function tab(name) { all('nav.tabs [role=tab]').forEach(e=>e.setAttribute('aria-selected',String(e.dataset.tab===name))); ['entries','import','test','settings'].forEach(n=>$("view-"+n).hidden=n!==name); }
  all('nav.tabs [role=tab]').forEach(e=>e.onclick=()=>tab(e.dataset.tab)); $('btn-open-import').onclick=()=>tab('import');
  function render() {
    const q=$('entries-search').value.toLowerCase(), f=$('entries-filter').value;
    const rows=entries.filter(e=>e.alias.toLowerCase().includes(q) && (f==='all' || (f==='enabled')===e.enabled));
    $('entries-body').innerHTML=rows.map(e=>`<tr data-alias="${escape(e.alias)}"><td><input type="checkbox" class="entry-toggle" ${e.enabled?'checked':''}></td><td>${escape(e.alias)}</td><td><span class="mono" title="${escape(e.sha256)}">${escape(e.sha256.slice(0,12))}…${escape(e.sha256.slice(-4))}</span></td><td class="num">${e.length}</td><td><button class="btn entry-delete">删除</button></td></tr>`).join('');
    $('entries-empty').hidden=rows.length>0; $('entries-count').textContent='共 '+entries.length+' 条';
  }
  async function reload() {
    const data=await action('list'); entries=data.entries||[]; render();
    $('bk-url').value=data.webdav.url||''; $('bk-user').value=data.webdav.user||''; $('bk-dir').value=data.webdav.directory||''; $('bk-enabled').checked=!!data.webdav.auto_backup;
  }
  $('entries-search').oninput=render; $('entries-filter').onchange=render;
  $('single-form').onsubmit=ev=>{ev.preventDefault(); run(async()=>{const alias=$('single-alias').value, value=$('single-value').value; const result=await action('add',{entries:[{alias,value}]}); if(result[0].status!=='ok') throw Error('条目未添加：'+({duplicate:'内容重复',alias_conflict:'别名冲突',invalid:'内容或别名为空'}[result[0].status]||result[0].status)); $('single-alias').value=''; $('single-value').value=''; await reload(); notice('条目已添加');});};
  $('entries-body').onchange=ev=>run(async()=>{if (!ev.target.matches('.entry-toggle')) return; await action('toggle',{alias:ev.target.closest('tr').dataset.alias,enabled:ev.target.checked}); await reload();});
  $('entries-body').onclick=ev=>{if (!ev.target.matches('.entry-delete')) return; pending=ev.target.closest('tr').dataset.alias; $('modal-delete-body').textContent='确定删除 '+pending+' 吗？删除后该内容不再被脱敏。'; $('modal-delete').classList.add('open');};
  all('[data-close-modal]').forEach(e=>e.onclick=()=>all('.modal-backdrop').forEach(m=>m.classList.remove('open')));
  $('modal-delete-confirm').onclick=()=>run(async()=>{await action('delete',{alias:pending}); $('modal-delete').classList.remove('open'); await reload();});
  function step(n) { [1,2,3].forEach(i=>$('import-step-'+i).hidden=i!==n); all('.stepper .step').forEach(e=>e.classList.toggle('active',Number(e.dataset.step)===n)); }
  all('.source-tabs button').forEach(b=>b.onclick=()=>{source=b.dataset.source; all('.source-tabs button').forEach(x=>x.setAttribute('aria-pressed',String(x===b))); $('import-paste-pane').hidden=source!=='paste'; $('import-file-pane').hidden=source!=='file';});
  $('import-clear').onclick=()=>{$('import-text').value=''; $('import-file').value='';};
  $('import-validate').onclick=()=>run(async()=>{
    const f=$('import-file').files[0]; if(source==='file' && !f) throw Error('请选择文件');
    const text=source==='file'?await f.text():$('import-text').value;
    const inputs=text.split(/\r?\n/).map((raw,i)=>{let line=raw.trim(); if(!line || line[0]==='#') return null; const at=line.indexOf('='); let alias=at>0?line.slice(0,at).trim():'ENTRY_'+(i+1); let value=at>0?line.slice(at+1).trim():line; if(value.length>=2 && ((value[0]==='"' && value.endsWith('"')) || (value[0]==="'" && value.endsWith("'")))) value=value.slice(1,-1); return {alias,value};}).filter(Boolean);
    if (!inputs.length) throw Error('没有可导入的行');
    const results=await action('preview',{entries:inputs}); preview=inputs.map((e,i)=>({...e,...results[i],selected:results[i].status==='ok'})); drawPreview(); step(2);
  });
  function drawPreview() {
    const show=$('preview-reveal').checked, labels={ok:'可写入',duplicate:'内容重复，将跳过',alias_conflict:'别名冲突',invalid:'内容或别名为空'};
    $('preview-body').innerHTML=preview.map((e,i)=>`<tr><td><input type="checkbox" data-i="${i}" ${e.selected?'checked':''} ${e.status==='ok'?'':'disabled'}></td><td>${i+1}</td><td>${escape(e.alias)}</td><td>${show?escape(e.value):escape(e.sha256||'')}</td><td>${e.length||0}</td><td>${labels[e.status]||escape(e.status)}</td></tr>`).join('');
    $('import-summary').textContent='共 '+preview.length+' 条'; $('import-commit-count').textContent=preview.filter(e=>e.selected).length;
  }
  $('preview-reveal').onchange=drawPreview; $('preview-check-all').onchange=ev=>{preview.forEach(e=>e.selected=e.status==='ok' && ev.target.checked); drawPreview();}; $('preview-body').onchange=ev=>{if(ev.target.dataset.i!==undefined){preview[Number(ev.target.dataset.i)].selected=ev.target.checked; drawPreview();}};
  $('import-back').onclick=()=>step(1);
  $('import-commit').onclick=()=>run(async()=>{const chosen=preview.filter(e=>e.selected).map(({alias,value})=>({alias,value})); if(!chosen.length) throw Error('请选择条目'); const result=await action('add',{entries:chosen}); $('import-result').textContent='已写入 '+result.filter(e=>e.status==='ok').length+' 条，其余重复或冲突'; preview=[]; $('import-text').value=''; $('import-file').value=''; step(3); await reload();});
  $('import-again').onclick=()=>step(1); $('import-view-entries').onclick=()=>{step(1);tab('entries');};
  let timer; $('test-input').value=''; $('test-input').oninput=()=>{clearTimeout(timer); timer=setTimeout(()=>run(async()=>{const out=await action('test',{text:$('test-input').value}); $('test-output').textContent=out.text; $('test-hits').textContent=out.hits;}),200);};
  async function saveConfig() {
    const url='/v0/management/plugins/cpa-plugin-desensitize/config'; const existing=await request(url,'GET',undefined); const prev=existing.webdav||{};
    const webdav={url:$('bk-url').value,user:$('bk-user').value,directory:$('bk-dir').value,auto_backup:$('bk-enabled').checked,password:$('bk-pass').value||prev.password||''};
    await request(url,'PATCH',{webdav}); $('bk-pass').value=''; notice('配置已保存，等待宿主重载');
  }
  const save=document.createElement('button'); save.className='btn sm'; save.textContent='保存设置'; $('bk-now').parentElement.appendChild(save); save.onclick=()=>run(saveConfig);
  $('bk-test').onclick=()=>run(async()=>{await action('dav_test'); notice('连接成功');}); $('bk-now').onclick=()=>run(async()=>{await action('backup'); notice('备份成功');}); $('bk-restore').onclick=()=>$('modal-restore').classList.add('open'); $('modal-restore-confirm').onclick=()=>run(async()=>{await action('restore'); $('modal-restore').classList.remove('open'); await reload(); notice('恢复成功');});
  $('state-export').onclick=()=>run(async()=>{const data=await action('export'); const a=document.createElement('a'); a.href=URL.createObjectURL(new Blob([JSON.stringify(data)],{type:'application/json'})); a.download='entries.json'; a.click(); URL.revokeObjectURL(a.href);});
  if (key) { run(async()=>{await reload();}); } else { notice('未找到面板管理密钥，请从 CPA 管理面板打开此页'); }
})();
