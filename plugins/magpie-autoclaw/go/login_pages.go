package main

import (
	"errors"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// 引导页沿用 Oh-My-CPA 控制台的调色板与形状约定：9 个核心 token、圆角 6/8/10/12、
// 边缘环 + 浅投影、墨色主按钮。独立标签页无法读父文档主题，按系统明暗切换。
const authPageCSS = `
*{box-sizing:border-box}
:root{
 color-scheme:light dark;
 --bg:#f7f7f8;--surface:#f0f0f2;--elevated:#fefefe;--fg:#1e1e20;--fg-2:#525255;--muted:#78787c;--border:#dcdcde;--accent:#1c6ba3;
 --ok:#0d7a56;--ok-bg:rgba(13,122,86,.10);--danger:#b3261e;--danger-bg:rgba(179,38,30,.08);--accent-bg:rgba(28,107,163,.09);
 --ring:rgba(30,30,32,.08);--shadow:0 1px 2px rgba(20,20,24,.04),0 10px 28px rgba(20,20,24,.06);
}
@media (prefers-color-scheme: dark){
 :root{
  --bg:#131314;--surface:#1b1b1c;--elevated:#212123;--fg:#e3e3e4;--fg-2:#a7a7ab;--muted:#7b7b7f;--border:#2b2b2d;--accent:#00a2fb;
  --ok:#3ecf9a;--ok-bg:rgba(62,207,154,.12);--danger:#ff7b72;--danger-bg:rgba(255,123,114,.10);--accent-bg:rgba(0,162,251,.12);
  --ring:rgba(227,227,228,.09);--shadow:0 1px 2px rgba(0,0,0,.35),0 12px 32px rgba(0,0,0,.35);
 }
}
html,body{margin:0;padding:0}
body{background:var(--bg);color:var(--fg);font:13px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;-webkit-font-smoothing:antialiased;min-height:100vh}
.shell{max-width:484px;margin:0 auto;padding:36px 16px 40px}
.brand{display:flex;align-items:center;gap:12px;margin:0 2px 18px}
.logo{width:44px;height:44px;border-radius:12px;display:block;flex:0 0 auto;box-shadow:var(--shadow)}
.brand h1{margin:0;font-size:19px;line-height:1.25;font-weight:650;letter-spacing:.1px}
.brand p{margin:2px 0 0;color:var(--muted);font-size:12.5px}
.tag{margin-left:auto;font-size:11.5px;color:var(--fg-2);background:var(--surface);border-radius:6px;padding:3px 8px;white-space:nowrap}
.card{background:var(--elevated);border-radius:12px;padding:16px;margin-bottom:10px;box-shadow:0 0 0 1px var(--ring),var(--shadow)}
.card.hidden,.hidden{display:none}
.step-head{display:flex;align-items:center;gap:8px;margin-bottom:10px}
.step-no{width:20px;height:20px;border-radius:50%;background:var(--accent-bg);color:var(--accent);font-size:11.5px;font-weight:650;display:inline-flex;align-items:center;justify-content:center;flex:0 0 auto}
.step-title{font-size:13px;font-weight:600;color:var(--fg)}
.hint{margin:0 0 10px;color:var(--fg-2);font-size:12.5px;line-height:1.6}
.hint:last-child{margin-bottom:0}
.options{display:grid;grid-template-columns:1fr 1fr;gap:8px}
.option{position:relative;display:flex;gap:10px;align-items:flex-start;padding:12px;border-radius:10px;background:var(--surface);cursor:pointer;box-shadow:0 0 0 1px transparent;transition:box-shadow .15s,background .15s}
.option input{position:absolute;opacity:0;pointer-events:none}
.option:hover{background:var(--elevated);box-shadow:0 0 0 1px var(--ring)}
.option.selected{background:var(--accent-bg);box-shadow:0 0 0 1.5px var(--accent)}
.option-mark{width:28px;height:28px;border-radius:8px;background:var(--elevated);color:var(--fg);display:inline-flex;align-items:center;justify-content:center;font-weight:700;font-size:14px;flex:0 0 auto;box-shadow:0 0 0 1px var(--ring)}
.option strong{display:block;font-size:13px;font-weight:600}
.option small{display:block;color:var(--muted);font-size:11.5px;line-height:1.45;margin-top:2px}
.btn{appearance:none;border:0;border-radius:8px;font:inherit;font-size:13px;font-weight:550;padding:9px 14px;cursor:pointer;display:inline-flex;align-items:center;justify-content:center;gap:6px;text-decoration:none;transition:opacity .15s,background .15s,box-shadow .15s}
.btn.primary{width:100%;background:var(--fg);color:var(--bg)}
.btn.primary:hover{opacity:.9}
.btn.primary:disabled{opacity:.45;cursor:default}
.btn.ghost{background:var(--surface);color:var(--fg)}
.btn.ghost:hover{background:var(--elevated);box-shadow:0 0 0 1px var(--ring)}
.btn.ghost:disabled{opacity:.45;cursor:default}
.btn.sm{width:auto;padding:6px 12px;font-size:12.5px}
.row{display:flex;gap:8px;align-items:center}
.row .btn{flex:1}
.field{display:block;margin-bottom:10px}
.field>span{display:block;font-size:12px;color:var(--fg-2);margin-bottom:5px}
input[type=tel],input[type=text],input:not([type]){width:100%;padding:10px 12px;border:0;border-radius:8px;background:var(--surface);color:var(--fg);font:inherit;font-size:14px;outline:none;box-shadow:0 0 0 1px var(--ring)}
input:focus{box-shadow:0 0 0 1.5px var(--accent);background:var(--elevated)}
input::placeholder{color:var(--muted)}
.phone-wrap{display:flex;align-items:stretch}
.phone-prefix{display:inline-flex;align-items:center;padding:0 10px;border-radius:8px 0 0 8px;background:var(--surface);color:var(--fg-2);font-size:13px;box-shadow:0 0 0 1px var(--ring);border-right:1px solid var(--ring)}
.phone-wrap input{border-radius:0 8px 8px 0}
.captcha-slot{display:none}
.captcha-slot.on{display:block;margin-bottom:10px;min-height:2px}
.url-box{background:var(--surface);border-radius:8px;padding:9px 10px;margin-bottom:10px;overflow:hidden}
.url-box code{display:block;font:11.5px/1.5 ui-monospace,SFMono-Regular,Consolas,monospace;color:var(--fg-2);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.status{background:var(--elevated);border-radius:12px;padding:12px 14px;margin-bottom:10px;box-shadow:0 0 0 1px var(--ring),var(--shadow)}
.status.hidden{display:none}
.status-wait{display:flex;align-items:center;gap:10px;color:var(--fg-2);font-size:12.5px;min-width:0}
.status-wait.hidden{display:none}
.status-wait span:last-child{word-break:break-word}
.spinner{width:14px;height:14px;border-radius:50%;border:2px solid var(--border);border-top-color:var(--accent);animation:spin .8s linear infinite;flex:0 0 auto}
@keyframes spin{to{transform:rotate(360deg)}}
.status-error-box.hidden{display:none}
.status-error-box{background:var(--danger-bg);border-radius:10px;padding:10px 12px}
.status-error{display:flex;gap:10px;align-items:flex-start;color:var(--danger);font-size:12.5px;line-height:1.55;word-break:break-word}
.status-error svg{flex:0 0 auto;margin-top:2px}
.done-head{display:flex;align-items:center;gap:10px;margin-bottom:12px}
.done-badge{width:26px;height:26px;border-radius:50%;background:var(--ok-bg);color:var(--ok);display:inline-flex;align-items:center;justify-content:center;font-weight:700;font-size:14px;flex:0 0 auto}
.done-badge.bad{background:var(--danger-bg);color:var(--danger)}
.done-head strong{display:block;font-size:14px;font-weight:650}
.done-head small{display:block;color:var(--muted);font-size:12px}
.sum-block{background:var(--surface);border-radius:10px;padding:12px;margin-bottom:8px}
.sum-label{font-size:11.5px;color:var(--muted);margin-bottom:4px}
.sum-value{font-size:17px;font-weight:650;letter-spacing:.1px;font-variant-numeric:tabular-nums}
.sum-account-name{font-size:15px;font-weight:650;word-break:break-word}
.sum-meta{font-size:12px;color:var(--fg-2);margin-top:3px;line-height:1.6;word-break:break-word}
.sum-row{display:flex;justify-content:space-between;gap:10px;font-size:12.5px;padding:4px 0}
.sum-row span:first-child{color:var(--fg-2)}
.sum-row span:last-child{font-variant-numeric:tabular-nums}
.sum-note{font-size:12px;color:var(--muted);line-height:1.65;margin:10px 0 0}
.foot{margin-top:14px;text-align:center;color:var(--muted);font-size:11.5px}
`

// authSummaryJS 由国际版/国内版两个页面共用：把 flow.summary 渲染成账号、积分与签到数据。
const authSummaryJS = `
function el(tag, cls, text){var n=document.createElement(tag); if(cls) n.className=cls; if(text!==undefined&&text!==null) n.textContent=String(text); return n}
function fmtNum(n){ if(typeof n!=='number'||!isFinite(n)) return '—'; return n.toLocaleString('zh-CN',{maximumFractionDigits:2}) }
function pad2(n){ return n<10?'0'+n:''+n }
function fmtDate(ms){ if(!ms) return '—'; var d=new Date(ms); if(isNaN(d.getTime())) return '—'; return d.getFullYear()+'/'+pad2(d.getMonth()+1)+'/'+pad2(d.getDate())+' '+pad2(d.getHours())+':'+pad2(d.getMinutes()) }
function sourceText(s){ var m={'sms':'手机验证码','oauth-google':'Google 授权','oauth-zai':'z.ai 授权','token':'Access Token'}; return m[s]||s||'—' }
function renderSummary(box, s){
  if(!box) return;
  box.textContent='';
  if(!s){ box.appendChild(el('p','hint','账号已保存，可返回控制台查看。')); return; }
  var acc=el('div','sum-block');
  acc.appendChild(el('div','sum-label','已登录账号'));
  acc.appendChild(el('div','sum-account-name', s.label||s.site_name||'AutoClaw 账号'));
  acc.appendChild(el('div','sum-meta',[s.site_name||s.site,'来源：'+sourceText(s.source),'有效期至 '+fmtDate(s.expires)].join(' · ')));
  box.appendChild(acc);
  if(typeof s.balance==='number'){
    var bal=el('div','sum-block');
    bal.appendChild(el('div','sum-label','积分余额'));
    bal.appendChild(el('div','sum-value',fmtNum(s.balance)));
    (s.wallets||[]).forEach(function(w){
      var r=el('div','sum-row');
      r.appendChild(el('span',null,(w&&w.name)||'积分'));
      r.appendChild(el('span',null,fmtNum(w&&w.balance)));
      bal.appendChild(r);
    });
    box.appendChild(bal);
  } else if(s.quota_error){
    var qe=el('div','sum-block');
    qe.appendChild(el('div','sum-label','积分余额'));
    qe.appendChild(el('div','sum-meta',s.quota_error));
    box.appendChild(qe);
  }
  if(s.checkin){
    var ck=s.checkin||{};
    var line='暂未获取到签到状态';
    if(ck.status==='claimed'){
      line='今日已签到';
      if(typeof ck.amount==='number'&&ck.amount>0) line+='，获得 '+fmtNum(ck.amount)+' 积分';
    } else if(ck.status==='unclaimed'){
      line='今日可签到';
      if(typeof ck.amount==='number'&&ck.amount>0) line+='，奖励 '+fmtNum(ck.amount)+' 积分';
      if(ck.card_visible===false) line+='（当前不可领）';
    }
    if(typeof ck.streak==='number'&&ck.streak>0) line+=' · 连签 '+ck.streak+' 天';
    var cb=el('div','sum-block');
    cb.appendChild(el('div','sum-label','每日签到'));
    cb.appendChild(el('div','sum-meta',line));
    box.appendChild(cb);
  }
}
`

const authStatusMarkup = `  <section class="status hidden" id="statusBox" aria-live="polite">
    <div class="status-wait hidden" id="statusWait"><span class="spinner" aria-hidden="true"></span><span id="waitText"></span></div>
    <div class="status-error-box hidden" id="statusError" role="alert">
      <div class="status-error"><svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="12" cy="12" r="9"></circle><path d="M12 7.5v5.5M12 16.4v.1"></path></svg><span id="errorText"></span></div>
    </div>
  </section>`

const authIntlPageHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>AutoClaw 授权登录 · 国际版</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<style>__CSS__</style></head>
<body>
<main class="shell">
  <header class="brand">
    <img class="logo" src="__LOGO__" alt="AutoClaw">
    <div><h1>AutoClaw</h1><p>国际版 · 网页授权登录</p></div>
    <span class="tag">Google / z.ai</span>
  </header>

  <section class="card" id="cardVendor">
    <div class="step-head"><span class="step-no">1</span><span class="step-title">选择授权账号</span></div>
    <div class="options" role="radiogroup" aria-label="授权账号">
      <label class="option selected" id="optGoogle">
        <input type="radio" name="v" value="google" checked>
        <span class="option-mark" aria-hidden="true">G</span>
        <span><strong>Google 账号</strong><small>使用 Google 帐号授权登录 AutoClaw</small></span>
      </label>
      <label class="option" id="optZai">
        <input type="radio" name="v" value="zai">
        <span class="option-mark" aria-hidden="true">z</span>
        <span><strong>z.ai 账号</strong><small>使用 z.ai 帐号授权登录 AutoClaw</small></span>
      </label>
    </div>
  </section>

  <section class="card" id="cardVerify">
    <div class="step-head"><span class="step-no">2</span><span class="step-title">完成安全验证</span></div>
    <p class="hint" id="verifyHint">点击「继续授权」，完成滑块验证后获取授权页地址。</p>
    <div class="captcha-slot" id="captchaEle"></div>
    <button class="btn primary" id="goBtn" type="button">继续授权</button>
  </section>

  <section class="card hidden" id="cardAuthorize">
    <div class="step-head"><span class="step-no">3</span><span class="step-title">在授权页完成登录</span></div>
    <p class="hint">授权页已在新标签页打开（若被拦截请点下面的按钮）。请在新页面登录并同意授权，完成后本页会自动更新。</p>
    <div class="url-box"><code id="authUrlText"></code></div>
    <a class="btn primary" id="authUrlBtn" target="_blank" rel="noopener noreferrer" href="#">打开授权页面</a>
  </section>

__STATUS__

  <section class="card hidden" id="cardDone">
    <div class="done-head"><span class="done-badge" aria-hidden="true">✓</span><div><strong>登录成功</strong><small>账号已保存到 CLIProxyAPI，可返回控制台查看。</small></div></div>
    <div id="summary"></div>
    <p class="sum-note">在 Oh-My-CPA 的「OAuth 管理」页可以看到该账号（分组 AutoClaw 国际版）；在「插件 → AutoClaw」页面可以查看额度并领取每日签到。现在可以关闭此页。</p>
  </section>

  <p class="foot">magpie-autoclaw · 由 Oh-My-CPA / CLIProxyAPI 发起的插件内登录</p>
</main>
<script>__SUMMARY_JS__</script>
<script>
(function(){
 var STATE='__STATE__', KEY='__KEY__';
 var $=function(id){return document.getElementById(id)};
 var done=false, submitted=false, captchaCfg={enabled:false}, captchaReady=false, captchaRequested=false, pollTimer=null;
 function q(path){return path+'?state='+encodeURIComponent(STATE)+'&k='+encodeURIComponent(KEY)}
 function post(action,extra){
   var body=Object.assign({state:STATE,k:KEY,action:action,vendor:vendor()},extra||{});
   return fetch('/api/cmd',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}).then(function(r){return r.json()});
 }
 function vendor(){var el=document.querySelector('input[name=v]:checked'); return el?el.value:'google'}
 function hide(el){el.classList.add('hidden')}
 function show(el){el.classList.remove('hidden')}
 function setWait(text){ show($('statusBox')); hide($('statusError')); show($('statusWait')); $('waitText').textContent=text||''; }
 function showError(text){ show($('statusBox')); hide($('statusWait')); show($('statusError')); $('errorText').textContent=text||'操作失败'; }
 function clearStatus(){ hide($('statusBox')); hide($('statusError')); hide($('statusWait')); }
 function setBusy(b){ var btn=$('goBtn'); btn.disabled=!!b; btn.textContent=b?'正在获取授权页…':'继续授权'; }
 function selectVendor(){
   var v=vendor();
   $('optGoogle').classList.toggle('selected', v==='google');
   $('optZai').classList.toggle('selected', v==='zai');
 }
 function submit(receipt){
   if(submitted||done) return;
   submitted=true; setBusy(true); setWait('正在获取授权页地址…');
   post('oauth_start',{receipt:receipt||''}).then(function(r){
     if(!r||!r.ok){ submitted=false; setBusy(false); showError((r&&r.error)||'操作失败'); }
   }).catch(function(){ submitted=false; setBusy(false); showError('无法连接本地登录服务，请重试'); });
 }
 function loadCaptcha(cfg){
   if(captchaRequested) return;
   captchaRequested=true;
   var s=document.createElement('script');
   s.src='https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js';
   s.onload=function(){
     try{
       window.initAliyunCaptcha({
         SceneId:cfg.scene_id, prefix:cfg.prefix||'',
         mode:'popup', element:'#captchaEle', button:'#goBtn',
         captchaVerifyCallback:function(params){
           var receipt=typeof params==='string'?params:(params&&typeof params.captchaVerifyParam==='string'?params.captchaVerifyParam:JSON.stringify(params||{}));
           submit(receipt);
           return {captchaResult:true};
         },
         captchaFailCallback:function(){ captchaReady=true; submitted=false; setBusy(false); showError('滑块验证未通过，请点击「继续授权」重试'); }
       });
       captchaReady=true;
     }catch(e){ showError('滑块初始化失败：'+(e&&e.message||e)); }
   };
   s.onerror=function(){ captchaRequested=false; showError('滑块组件加载失败，请检查网络后刷新页面重试'); };
   document.head.appendChild(s);
 }
 $('goBtn').addEventListener('click',function(){
   if(done||submitted) return;
   if(captchaCfg.enabled){
     if(!captchaReady){ showError('滑块组件仍在加载，请稍候再试'); }
     return;
   }
   submit('');
 });
 document.querySelectorAll('input[name=v]').forEach(function(el){
   el.addEventListener('change',function(){
     selectVendor();
     if(done||submitted) return;
     clearStatus();
     post('vendor',{vendor:vendor()}).catch(function(){});
   });
 });
 function renderDone(summary){
   done=true; if(pollTimer){clearInterval(pollTimer); pollTimer=null;}
   hide($('cardVendor')); hide($('cardVerify')); hide($('cardAuthorize')); hide($('statusBox')); hide($('statusWait')); hide($('statusError'));
   show($('cardDone'));
   renderSummary($('summary'), summary);
 }
 function render(f){
   if(!f) return;
   if(f.status==='done'||f.step==='done'){ renderDone(f.summary); return; }
   selectVendor();
   var step=f.step||'oauth';
   if(f.error){
     submitted=false; setBusy(false);
     if(step!=='oauth_wait'){ hide($('cardAuthorize')); }
     show($('cardVerify'));
     showError(f.error);
     return;
   }
   if(step==='oauth_wait'||step==='exchanging'){
     submitted=true; setBusy(true);
     hide($('cardVerify'));
     if(f.authorize_url){
       hide($('cardVendor'));
       show($('cardAuthorize'));
       $('authUrlBtn').href=f.authorize_url;
       $('authUrlText').textContent=f.authorize_url;
     }
     setWait(step==='exchanging' ? (f.message||'授权成功，正在换取登录令牌…') : (f.message||'等待在授权页完成登录…'));
     return;
   }
   if(submitted){ setWait(f.message||'正在获取授权页地址…'); }
   else { clearStatus(); hide($('cardAuthorize')); show($('cardVerify')); }
 }
 function refresh(){
   fetch(q('/api/flow'),{cache:'no-store'}).then(function(r){return r.json()}).then(render).catch(function(){});
 }
 fetch(q('/api/flow'),{cache:'no-store'}).then(function(r){return r.json()}).then(function(f){
   captchaCfg=(f&&f.captcha_config)||{enabled:false};
   if(captchaCfg.enabled){
     $('captchaEle').classList.add('on');
     loadCaptcha(captchaCfg);
   } else {
     $('verifyHint').textContent='无需滑块验证，点击「继续授权」即可获取授权页地址。';
   }
   render(f);
   pollTimer=setInterval(refresh, 1000);
 }).catch(function(){ showError('无法连接本地登录服务，请返回控制台重新发起登录'); });
})();
</script>
</body></html>`

const authCNPageHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>AutoClaw 授权登录 · 国内版</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<style>__CSS__</style></head>
<body>
<main class="shell">
  <header class="brand">
    <img class="logo" src="__LOGO__" alt="AutoClaw">
    <div><h1>AutoClaw</h1><p>国内版 · 手机验证码登录</p></div>
    <span class="tag">+86 短信</span>
  </header>

  <section class="card" id="cardPhone">
    <div class="step-head"><span class="step-no">1</span><span class="step-title">输入手机号</span></div>
    <label class="field"><span>手机号码</span>
      <div class="phone-wrap"><span class="phone-prefix">+86</span><input id="phone" type="tel" inputmode="numeric" maxlength="11" autocomplete="tel-national" placeholder="11 位手机号"></div>
    </label>
    <p class="hint">验证码将发送到该手机号绑定的 AutoClaw 国内版账号。</p>
    <button class="btn primary" id="sendBtn" type="button">发送验证码</button>
  </section>

  <section class="card hidden" id="cardCode">
    <div class="step-head"><span class="step-no">2</span><span class="step-title">输入短信验证码</span></div>
    <p class="hint" id="phoneTip"></p>
    <label class="field"><span>验证码</span><input id="code" inputmode="numeric" autocomplete="one-time-code" maxlength="8" placeholder="请输入收到的验证码"></label>
    <div class="row"><button class="btn ghost" id="resendBtn" type="button">重新发送</button><button class="btn primary" id="verifyBtn" type="button">登录</button></div>
  </section>

__STATUS__

  <section class="card hidden" id="cardDone">
    <div class="done-head"><span class="done-badge" aria-hidden="true">✓</span><div><strong>登录成功</strong><small>账号已保存到 CLIProxyAPI，可返回控制台查看。</small></div></div>
    <div id="summary"></div>
    <p class="sum-note">在 Oh-My-CPA 的「OAuth 管理」页可以看到该账号（分组 AutoClaw 国内版）；在「插件 → AutoClaw」页面可以查看额度并领取每日签到。现在可以关闭此页。</p>
  </section>

  <p class="foot">magpie-autoclaw · 由 Oh-My-CPA / CLIProxyAPI 发起的插件内登录</p>
</main>
<script>__SUMMARY_JS__</script>
<script>
(function(){
 var STATE='__STATE__', KEY='__KEY__';
 var $=function(id){return document.getElementById(id)};
 var done=false, sending=false, verifying=false, pollTimer=null, countTimer=null, countdown=0;
 function q(path){return path+'?state='+encodeURIComponent(STATE)+'&k='+encodeURIComponent(KEY)}
 function post(action,extra){
   var body=Object.assign({state:STATE,k:KEY,action:action},extra||{});
   return fetch('/api/cmd',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}).then(function(r){return r.json()});
 }
 function hide(el){el.classList.add('hidden')}
 function show(el){el.classList.remove('hidden')}
 function setWait(text){ show($('statusBox')); hide($('statusError')); show($('statusWait')); $('waitText').textContent=text||''; }
 function showError(text){ show($('statusBox')); hide($('statusWait')); show($('statusError')); $('errorText').textContent=text||'操作失败'; }
 function clearStatus(){ hide($('statusBox')); hide($('statusError')); hide($('statusWait')); }
 function mask(p){ return String(p||'').replace(/^(\d{3})\d{4}(\d{4})$/,'$1****$2'); }
 function setSendBusy(b){ sending=!!b; var btn=$('sendBtn'); btn.disabled=!!b; btn.textContent=b?'正在发送…':'发送验证码'; }
 function setVerifyBusy(b){ verifying=!!b; var btn=$('verifyBtn'); btn.disabled=!!b; btn.textContent=b?'正在登录…':'登录'; }
 function startCountdown(){
   countdown=60;
   var btn=$('resendBtn'); btn.disabled=true; btn.textContent='重新发送（'+countdown+'s）';
   if(countTimer) clearInterval(countTimer);
   countTimer=setInterval(function(){
     countdown--;
     if(countdown<=0){ clearInterval(countTimer); countTimer=null; btn.disabled=false; btn.textContent='重新发送'; }
     else { btn.textContent='重新发送（'+countdown+'s）'; }
   },1000);
 }
 function sendCode(isResend){
   if(sending||done) return;
   var phone=($('phone').value||'').trim();
   if(!/^1\d{10}$/.test(phone)){ showError('请输入 11 位手机号（不带 +86）'); return; }
   if(isResend && countdown>0) return;
   setSendBusy(true); setWait('正在发送验证码…');
   post('send_code',{phone:phone}).then(function(r){
     if(!r||!r.ok){ setSendBusy(false); showError((r&&r.error)||'发送失败'); return; }
     if(isResend){ setWait('正在重新发送验证码…'); startCountdown(); }
   }).catch(function(){ setSendBusy(false); showError('无法连接本地登录服务，请重试'); });
 }
 function verify(){
   if(verifying||done) return;
   var code=($('code').value||'').trim();
   if(!code){ showError('请输入收到的验证码'); return; }
   setVerifyBusy(true); setWait('正在登录…');
   post('verify',{code:code}).then(function(r){
     if(!r||!r.ok){ setVerifyBusy(false); showError((r&&r.error)||'登录失败'); }
   }).catch(function(){ setVerifyBusy(false); showError('无法连接本地登录服务，请重试'); });
 }
 $('sendBtn').addEventListener('click',function(){ sendCode(false); });
 $('resendBtn').addEventListener('click',function(){ sendCode(true); });
 $('verifyBtn').addEventListener('click',verify);
 $('code').addEventListener('keydown',function(e){ if(e.key==='Enter') verify(); });
 $('phone').addEventListener('keydown',function(e){ if(e.key==='Enter') sendCode(false); });
 function renderDone(summary){
   done=true; if(pollTimer){clearInterval(pollTimer); pollTimer=null;}
   if(countTimer){clearInterval(countTimer); countTimer=null;}
   hide($('cardPhone')); hide($('cardCode')); hide($('statusBox')); hide($('statusWait')); hide($('statusError'));
   show($('cardDone'));
   renderSummary($('summary'), summary);
 }
 function render(f){
   if(!f) return;
   if(f.status==='done'||f.step==='done'){ renderDone(f.summary); return; }
   var step=f.step||'phone';
   if(f.error){
     setSendBusy(false); setVerifyBusy(false);
     if(step==='code'||step==='verifying'){ hide($('cardPhone')); show($('cardCode')); } else { show($('cardPhone')); hide($('cardCode')); }
     showError(f.error);
     return;
   }
   if(step==='phone'){ show($('cardPhone')); hide($('cardCode')); clearStatus(); return; }
   if(step==='sending'){ setSendBusy(true); setWait(f.message||'正在发送验证码…'); return; }
   if(step==='code'){
     setSendBusy(false); setVerifyBusy(false);
     hide($('cardPhone')); show($('cardCode'));
     $('phoneTip').textContent=f.message||('验证码已发送到 '+(f.phone?mask(f.phone):'绑定手机'));
     clearStatus();
     if(!countTimer && countdown<=0 && $('resendBtn').disabled){ $('resendBtn').disabled=false; $('resendBtn').textContent='重新发送'; }
     return;
   }
   if(step==='verifying'){
     setVerifyBusy(true);
     hide($('cardPhone')); show($('cardCode'));
     setWait(f.message||'正在登录…');
     return;
   }
 }
 function refresh(){
   fetch(q('/api/flow'),{cache:'no-store'}).then(function(r){return r.json()}).then(render).catch(function(){});
 }
 fetch(q('/api/flow'),{cache:'no-store'}).then(function(r){return r.json()}).then(function(f){
   if(f&&f.step==='code'||(f&&f.step==='verifying')){ /* 已经开始，刷新时直接进入验证码步骤 */ }
   render(f);
   if(f&&(f.step==='code'||f.step==='sending'||f.step==='verifying')&&!countTimer){ startCountdown(); }
   pollTimer=setInterval(refresh, 1000);
 }).catch(function(){ showError('无法连接本地登录服务，请返回控制台重新发起登录'); });
})();
</script>
</body></html>`

func renderAuthPage(site, id, key string) string {
	tpl := authIntlPageHTML
	if isCN(site) {
		tpl = authCNPageHTML
	}
	return strings.NewReplacer(
		"__CSS__", authPageCSS,
		"__SUMMARY_JS__", authSummaryJS,
		"__STATUS__", authStatusMarkup,
		"__STATE__", id,
		"__KEY__", key,
		"__LOGO__", logoDataURL(),
	).Replace(tpl)
}

// writeNoticePage 渲染引导页之外的简短结果页（回调完成/失败、会话失效）。
func writeNoticePage(w http.ResponseWriter, status int, title, text, backURL, backLabel string, ok bool) {
	badge := "✓"
	badgeClass := "done-badge"
	if !ok {
		badge = "!"
		badgeClass = "done-badge bad"
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>AutoClaw 授权登录</title>`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark">`)
	b.WriteString(`<style>`)
	b.WriteString(authPageCSS)
	b.WriteString(`</style></head><body><main class="shell">`)
	b.WriteString(`<header class="brand"><img class="logo" src="`)
	b.WriteString(html.EscapeString(logoDataURL()))
	b.WriteString(`" alt="AutoClaw"><div><h1>AutoClaw</h1><p>授权登录</p></div></header>`)
	b.WriteString(`<section class="card"><div class="done-head"><span class="` + badgeClass + `" aria-hidden="true">` + badge + `</span><div><strong>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</strong></div></div><p class="hint">`)
	b.WriteString(html.EscapeString(text))
	b.WriteString(`</p>`)
	if backURL != "" && backLabel != "" {
		b.WriteString(`<a class="btn primary" href="`)
		b.WriteString(html.EscapeString(backURL))
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(backLabel))
		b.WriteString(`</a>`)
	}
	b.WriteString(`</section><p class="foot">magpie-autoclaw · 由 Oh-My-CPA / CLIProxyAPI 发起的插件内登录</p></main></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, b.String())
}

// flowSummary 是登录成功后随引导页展示的账号数据快照，在 host 回调上下文里读取一次。
type flowSummary struct {
	Label      string          `json:"label"`
	Site       string          `json:"site"`
	SiteName   string          `json:"site_name"`
	Source     string          `json:"source,omitempty"`
	Expires    int64           `json:"expires,omitempty"`
	Balance    *float64        `json:"balance,omitempty"`
	Wallets    []walletSummary `json:"wallets,omitempty"`
	Checkin    map[string]any  `json:"checkin,omitempty"`
	QuotaError string          `json:"quota_error,omitempty"`
}

type walletSummary struct {
	Name    string  `json:"name"`
	Balance float64 `json:"balance"`
}

// flowRetentionAfterDone 是登录完成后保留会话快照的时长：引导页据此继续展示账号与额度数据。
const flowRetentionAfterDone = 30 * time.Minute

// buildFlowSummary 用当前持卡人身份读取积分余额与签到状态，任何失败都降级为带说明的快照。
func buildFlowSummary(sender httpSender, auth pluginapi.AuthData) *flowSummary {
	c, err := readCredential(auth.StorageJSON)
	if err != nil {
		return nil
	}
	site := c.site()
	out := &flowSummary{
		Label:    c.label(),
		Site:     site,
		SiteName: displayName(site),
		Source:   c.Source,
		Expires:  c.Expires,
	}
	data, tries := fetchWallets(sender, c.Access, walletRoutes(site))
	if data != nil && data.TotalBalance != nil {
		balance := *data.TotalBalance
		out.Balance = &balance
		for _, w := range data.Wallets {
			if w.Display != nil && !*w.Display {
				continue
			}
			out.Wallets = append(out.Wallets, walletSummary{
				Name:    firstNonEmpty(w.DisplayName, w.PublicWalletType, "积分"),
				Balance: w.Balance,
			})
		}
	} else {
		out.QuotaError = walletsError(tries)
	}
	if card, cardErr := readCheckinCard(sender, c.Access, site); cardErr == nil {
		checkin := map[string]any{
			"status":       "unclaimed",
			"card_visible": card["card_visible"] == true,
		}
		if card["claim_status"] == "claimed" {
			checkin["status"] = "claimed"
			if amount := optNumber(card["claimed_amount"]); amount != nil {
				checkin["amount"] = *amount
			}
		} else if daily, ok := card["daily"].(map[string]any); ok {
			if amount := optNumber(daily["amount"]); amount != nil {
				checkin["amount"] = *amount
			}
			if streak := cardStreakFromAny(daily["streak"]); streak != nil {
				checkin["streak"] = *streak
			}
		}
		if streak := cardStreakFromAny(card["streak"]); streak != nil {
			checkin["streak"] = *streak
		}
		out.Checkin = checkin
	}
	return out
}

var errFlowFinished = errors.New("本次登录已完成")
