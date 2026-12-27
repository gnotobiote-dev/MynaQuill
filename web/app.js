import * as pdfjs from './pdf.min.mjs';
pdfjs.GlobalWorkerOptions.workerSrc='./pdf.worker.min.mjs';
const $=i=>document.getElementById(i),token=location.hash.slice(1);
const api=(p,o={})=>fetch('/api/'+p,{...o,headers:{'X-Token':token}}).then(r=>{if(r.status===403)throw Error('この画面は古くなっています。MynaQuill.exe を起動し直してください。');return r.json();});
api('version').then(r=>$('ver').textContent='v'+r.version).catch(e=>say(e.message));
const live=new EventSource('/api/live?t='+token);
let gone;live.onerror=()=>{clearTimeout(gone);gone=setTimeout(()=>{if(live.readyState!==1)say('MynaQuill本体が終了しています。起動し直してください。');},4000);};
let src=null,name='',pdf=null,page=null,vp=null,cur=1,busy=false,png=null,ratio=2,box=null,raw=null;
const say=t=>{$('msg').textContent=t||'';};
const b64=b=>new Promise(r=>{const f=new FileReader();f.onload=()=>r(f.result.slice(f.result.indexOf(',')+1));f.readAsDataURL(new Blob([b]));});
function ready(){$('go').disabled=busy||!src||($('tsa').value==='*'&&!/^https?:\/\/[^\s/]/.test($('turl').value.trim()))||!$('agree').checked||$('pin').value.length<6||($('kind').value!=='none'&&!png);}
async function open_(f){say('');$('ok').hidden=true;try{const b=new Uint8Array(await f.arrayBuffer());const d=await pdfjs.getDocument({data:b.slice(),cMapUrl:'./cmaps/',cMapPacked:true,standardFontDataUrl:'./standard_fonts/',isEvalSupported:false}).promise;
    src=b;name=f.name;pdf=d;cur=1;$('drop').hidden=true;$('doc').hidden=false;box=null;await show();}
  catch(e){say(e.name==='PasswordException'?'パスワードのかかったPDFには署名できません。':'このPDFを開けませんでした。');}ready();}
let drawing=0;
async function show(){const my=++drawing;page=await pdf.getPage(cur);const v0=page.getViewport({scale:1}),w=Math.max(320,$('view').clientWidth-48),s=Math.min(w/v0.width,1.6);if(my!==drawing)return;vp=page.getViewport({scale:s});const d=devicePixelRatio||1,c=document.createElement('canvas');c.id='cv';c.width=vp.width*d;c.height=vp.height*d;c.style.width=vp.width+'px';c.style.height=vp.height+'px';
  $('cv').replaceWith(c);$('pno').textContent=cur+' / '+pdf.numPages;$('prev').disabled=cur<2;$('next').disabled=cur>=pdf.numPages;place();await page.render({canvasContext:c.getContext('2d'),viewport:vp,transform:[d,0,0,d,0,0]}).promise.catch(()=>{});}
function place(){const e=$('st');if($('kind').value==='none'||!png||!vp){e.hidden=true;return;}const W=vp.width,H=vp.height;
  if(!box){const w=Math.min($('kind').value==='image'?W*.14:W*.3,H*.2*ratio);box={x:W-w-W*.08,y:H-w/ratio-H*.08,w};}
  box.w=Math.max(16,Math.min(box.w,W,H*ratio));box.x=Math.max(0,Math.min(W-box.w,box.x));box.y=Math.max(0,Math.min(H-box.w/ratio,box.y));
  Object.assign(e.style,{left:box.x+'px',top:box.y+'px',width:box.w+'px',height:box.w/ratio+'px'});e.firstChild.src=png;e.hidden=false;}
{let g=null;const e=$('st');e.onpointerdown=v=>{e.setPointerCapture(v.pointerId);g={x:v.clientX,y:v.clientY,b:{...box},r:v.target.tagName==='I'};v.preventDefault();};
 e.onpointermove=v=>{if(!g)return;const dx=v.clientX-g.x,dy=v.clientY-g.y;if(g.r)box.w=g.b.w+Math.max(dx,dy*ratio);else{box.x=g.b.x+dx;box.y=g.b.y+dy;}place();};e.onpointerup=e.onpointercancel=()=>g=null;}
const iso=d=>{const z=n=>String(Math.abs(n)).padStart(2,'0'),o=-d.getTimezoneOffset();return `${d.getFullYear()}-${z(d.getMonth()+1)}-${z(d.getDate())}T${z(d.getHours())}:${z(d.getMinutes())}:${z(d.getSeconds())}${o<0?'-':'+'}${z(Math.trunc(o/60))}:${z(o%60)}`;};
let at=new Date();
const FF='"Yu Gothic UI","Hiragino Sans","Noto Sans JP",sans-serif';
let holder='',logo='app',mark=null,logos=[],loaded=false; // holder: 証明書の氏名(署名時に取得) logos: 追加した透かし logo: 選択中(-1なし 'app'=MynaQuillのマーク)
const MAXLOGO=20;
/* 枠に収まる最大の文字で、行を折り返して描く。英数字の並び(ISO 8601など)は途中で切らず、[見出し,値]は値が1行に収まるなら見出しの後で改行する */
function fitText(x,lines,X,Y,W,H,max,weight,mid){
  const lay=f=>{x.font=`${weight} ${f}px ${FF}`;const out=[];for(const it of lines){let s=it;if(Array.isArray(it)){s=it[0]+it[1];if(x.measureText(s).width>W&&x.measureText(it[1]).width<=W){out.push(it[0].trimEnd(),it[1]);continue;}}let l='';for(const t of s.match(/[\x21-\x7e]+|\s+|[^\x21-\x7e\s]/g)||[]){if(!/\s/.test(t)&&x.measureText(t).width>W)return null;if(x.measureText(l+t).width>W&&l.trim()){out.push(l.trimEnd());l=/^\s/.test(t)?'':t;}else l+=t;}if(l.trim())out.push(l.trimEnd());}return out.length*f*1.32<=H?out:null;};
  let f=max,L=null;while(f>8&&!(L=lay(f)))f-=1;if(!L)return;x.textBaseline='middle';x.textAlign='left';const h=f*1.32,y0=Y+(mid?(H-L.length*h)/2:0);L.forEach((l,k)=>x.fillText(l,X,y0+h*(k+.5)));}
function water(x,W,H,k){if(!mark)return;const s=Math.min(W*k/mark.width,H*k/mark.height),w=mark.width*s,h=mark.height*s;x.save();x.globalAlpha=$('wop').value/100;x.imageSmoothingQuality='high';x.drawImage(mark,(W-w)/2,(H-h)/2,w,h);x.restore();}
function stamp(){const k=$('kind').value;$('cd').hidden=k!=='card';$('tx').hidden=k!=='text';$('im').hidden=k!=='image';$('dt').hidden=$('wm').hidden=k!=='text'&&k!=='card';const c=document.createElement('canvas'),x=c.getContext('2d');png=null;
  const m=$('sdate').value,when=m?[m==='d'?iso(at).slice(0,10):iso(at)]:[];
  if(k==='card'){const nm=$('cname').value.trim(),r=+$('cshape').value;c.width=1200;c.height=1200/r;const W=c.width,H=c.height,p=24;water(x,W,H,.96);x.fillStyle='#111';
    const w=$('clang').value==='en'?['Digitally signed by: ','(from certificate when signing)','Date: ','Reason: ']:['デジタル署名者：','（署名時に証明書から入ります）','日時：','理由：'],L=[[w[0],holder||w[1]]].concat(when.map(t=>[w[2],t]));const why=$('reason').value.trim();if(why)L.push([w[3],why]);
    if(nm)fitText(x,[nm],p,p,W*.44-p,H-2*p,170,500,true);const a=nm?W*.47:p;fitText(x,L,a,p,W-p-a,H-2*p,64,500,true);png=c.toDataURL('image/png');}
  if(k==='text'){const t=$('stext').value.trim();if(t){const L=[t].concat(when),F=n=>`${n?500:700} ${n?40:64}px ${FF}`;
      let w=0;L.forEach((s,i)=>{x.font=F(i);w=Math.max(w,x.measureText(s).width);});c.width=Math.ceil(w+64);c.height=L.length>1?176:116;water(x,c.width,c.height,.86);x.strokeStyle=x.fillStyle='#b3261e';x.lineWidth=5;x.strokeRect(5,5,c.width-10,c.height-10);x.textAlign='center';x.textBaseline='middle';L.forEach((s,i)=>{x.font=F(i);x.fillText(s,c.width/2,i?130:60);});png=c.toDataURL('image/png');}}
  if(k==='image'&&raw){const s=Math.min(1,1000/Math.max(raw.width,raw.height));c.width=Math.max(1,raw.width*s);c.height=Math.max(1,raw.height*s);x.drawImage(raw,0,0,c.width,c.height);
    if($('white').checked)unwhite(x,c);png=c.toDataURL('image/png');}
  if(png)ratio=c.width/c.height;place();ready();}
function unwhite(x,c){const d=x.getImageData(0,0,c.width,c.height),a=d.data;for(let i=0;i<a.length;i+=4){const m=Math.min(a[i],a[i+1],a[i+2]);if(m>190)a[i+3]=a[i+3]*Math.max(0,(245-m)/55);}x.putImageData(d,0,0);}
/* 画像の読み込み：白地と余白を除き、長辺1000画素のPNGにする。SVGは大きく描いてから縮める */
const loadImg=u=>new Promise((r,e)=>{const i=new Image();i.onload=()=>r(i);i.onerror=()=>e(Error('image'));i.src=u;});
async function clean(f,white){const u=URL.createObjectURL(f);try{const im=await loadImg(u),svg=f.type==='image/svg+xml',iw=im.naturalWidth||1000,ih=im.naturalHeight||1000,s=svg?3000/Math.max(iw,ih):Math.min(1,3000/Math.max(iw,ih));
    let c=document.createElement('canvas');c.width=Math.max(1,Math.round(iw*s));c.height=Math.max(1,Math.round(ih*s));let x=c.getContext('2d',{willReadFrequently:true});x.imageSmoothingQuality='high';x.drawImage(im,0,0,c.width,c.height);if(white)unwhite(x,c);
    const d=x.getImageData(0,0,c.width,c.height).data;let x0=c.width,y0=c.height,x1=-1,y1=-1;for(let y=0,k=3;y<c.height;y++)for(let q=0;q<c.width;q++,k+=4)if(d[k]>8){if(q<x0)x0=q;if(q>x1)x1=q;if(y<y0)y0=y;if(y>y1)y1=y;}
    if(x1<0)throw Error('blank');const w=x1-x0+1,h=y1-y0+1,t=Math.min(1,1000/Math.max(w,h)),o=document.createElement('canvas');o.width=Math.max(1,Math.round(w*t));o.height=Math.max(1,Math.round(h*t));x=o.getContext('2d');x.imageSmoothingQuality='high';x.drawImage(c,x0,y0,w,h,0,0,o.width,o.height);return o.toDataURL('image/png');}finally{URL.revokeObjectURL(u);}}
const imgErr=e=>say(e.message==='blank'?'画像が真っ白か透明なので使えません。':'画像を開けませんでした。PNG・JPEG・SVGに対応しています。');
/* 透かしロゴ：追加したものを一覧に記憶する */
let pickNo=0;
async function pickLogo(n){const my=++pickNo;try{const u=n==='app'?'mark.svg':logos[n],i=u?await loadImg(u):null;if(my!==pickNo)return;logo=i?n:-1;mark=i;}catch(_){say('ロゴを読み込めませんでした。');}
  for(const b of $('logos').children)b.setAttribute('aria-pressed',b.dataset.n===String(logo));$('wdel').hidden=!(logo>=0);stamp();save();}
function logoRow(){const d=$('logos');d.innerHTML='';const add=(n,label,src)=>{const b=document.createElement('button');b.type='button';b.dataset.n=n;b.setAttribute('aria-label',label);if(src){const i=new Image();i.src=src;i.alt='';b.append(i);}else b.textContent=label;b.onclick=()=>n==='add'?$('wfile').click():pickLogo(n);d.append(b);};
  add(-1,'なし');add('app','MynaQuillのマーク','mark.svg');logos.forEach((l,i)=>add(i,'ロゴ'+(i+1),l));if(logos.length<MAXLOGO)add('add','＋追加');}
$('wfile').onchange=async e=>{const F=[...e.target.files];e.target.value='';if(!F.length)return;say('');let n=0;for(const f of F){if(logos.length>=MAXLOGO){say(`ロゴは${MAXLOGO}個まで記憶できます。`);break;}try{logos.push(await clean(f,true));n++;}catch(x){imgErr(x);}}if(n){logoRow();await pickLogo(logos.length-1);}};
$('wdel').onclick=()=>{if(!(logo>=0))return;logos.splice(logo,1);logoRow();pickLogo(-1);};
/* 印の設定は変えるたびに記憶する。パスワードと証明書の氏名は含めない */
const KEYS=['kind','cname','clang','cshape','stext','sdate','wop'],DEF=Object.fromEntries(KEYS.map(k=>[k,$(k).value]));
let saveT=0,rawURL=null;
const save=now=>{if(!loaded)return;clearTimeout(saveT);saveT=setTimeout(()=>api('settings',{method:'PUT',body:JSON.stringify({v:2,f:Object.fromEntries(KEYS.map(k=>[k,$(k).value])),logo,logos,image:rawURL})}).then(r=>{if(r.error)say(r.error);}).catch(()=>{}),now?0:400);};
$('forget').onclick=async()=>{if(!confirm('このパソコンに記憶した名前・ロゴ・印の設定をすべて消します。元に戻せません。'))return;clearTimeout(saveT);loaded=false;try{const r=await api('settings',{method:'DELETE'});if(r.error)say(r.error);}catch(e){say(e.message);}
  for(const k of KEYS)$(k).value=DEF[k];logos=[];raw=null;rawURL=null;box=null;logoRow();await pickLogo('app');loaded=true;};
const okPNG=v=>typeof v==='string'&&v.startsWith('data:image/png;base64,');
logoRow();
(async()=>{try{const s=await api('settings');if(s&&s.f){for(const k of KEYS)if(typeof s.f[k]==='string')$(k).value=s.f[k];if(!$('kind').value)$('kind').value='none';
    logos=(Array.isArray(s.logos)?s.logos:[s.own]).filter(okPNG).slice(0,MAXLOGO);if(okPNG(s.image)){rawURL=s.image;raw=await loadImg(rawURL).catch(()=>null);}logoRow();await pickLogo(Number.isInteger(s.logo)&&s.v===2?s.logo:logos.length?0:'app');}else await pickLogo('app');}catch(_){}loaded=true;})();
const seek=()=>{if(!$('st').hidden)$('st').scrollIntoView({block:'center'});};$('kind').onchange=()=>{box=null;stamp();save();seek();};for(const k of KEYS)$(k).addEventListener('input',()=>save());$('stext').onchange=$('cname').onchange=seek;$('stext').oninput=$('cname').oninput=$('reason').oninput=$('wop').oninput=$('sdate').onchange=$('white').onchange=stamp;$('clang').onchange=stamp;$('cshape').onchange=()=>{box=null;stamp();seek();};
$('pimg').onclick=()=>$('img').click();$('img').onchange=async e=>{const f=e.target.files[0];e.target.value='';if(!f)return;try{rawURL=await clean(f,false);raw=await loadImg(rawURL);box=null;stamp();save();seek();}catch(x){imgErr(x);}};
$('pick').onclick=$('other').onclick=()=>$('file').click();$('file').onchange=e=>{const f=e.target.files[0];e.target.value='';if(f)open_(f);};
addEventListener('dragover',e=>e.preventDefault());addEventListener('drop',e=>{e.preventDefault();const f=e.dataTransfer.files[0];if(f&&!busy)open_(f);});
$('prev').onclick=()=>{if(cur>1){cur--;show();}};$('next').onclick=()=>{if(cur<pdf.numPages){cur++;show();}};
let rt;addEventListener('resize',()=>{clearTimeout(rt);rt=setTimeout(()=>{if(pdf&&!busy){const k=box&&{x:box.x/vp.width,y:box.y/vp.height,w:box.w/vp.width};show().then(()=>{if(k){box={x:k.x*vp.width,y:k.y*vp.height,w:k.w*vp.width};place();}});}},200);});
$('agree').onchange=$('pin').oninput=$('turl').oninput=ready;$('tsa').onchange=()=>{$('tul').hidden=$('tsa').value!=='*';ready();};
function left(n){$('fl').hidden=!(n>0&&n<=2);if(n>2)$('force').checked=false;return n===0?'署名用パスワードがロックされています。窓口での初期化が必要です。':`パスワードの残り回数 ${n}回`;}
async function check(){$('chk').disabled=true;$('card').textContent='確認しています…';try{const r=await api('card');$('card').textContent=r.busy?'処理中です':r.error||`マイナンバーカードを認識しました（${left(r.left)}）`;}catch(e){$('card').textContent=e.message;}$('chk').disabled=false;}
$('chk').onclick=check;check();
$('go').onclick=async()=>{busy=true;ready();say('');$('ok').hidden=true;$('go').textContent='署名しています。カードを動かさないでください';
  at=new Date();if($('kind').value==='text'||$('kind').value==='card')stamp();save(true);
  try{const q={lock:$('lock').checked,at:iso(at),tsa:$('tsa').value==='*'?$('turl').value.trim():$('tsa').value,pin:$('pin').value,force:$('force').checked,reason:$('reason').value.trim(),page:0};$('pin').value='';
    if($('kind').value!=='none'){const h=box.w/ratio,a=vp.convertToPdfPoint(box.x,box.y),b=vp.convertToPdfPoint(box.x+box.w,box.y+h);q.rect=[Math.min(a[0],b[0]),Math.min(a[1],b[1]),Math.max(a[0],b[0]),Math.max(a[1],b[1])];q.stamp=png.slice(png.indexOf(',')+1);q.page=cur-1;}
    const card=$('kind').value==='card';
    q.pdf=await b64(src);let r;
    if(card){r=await api('sign',{method:'POST',body:JSON.stringify({...q,probe:true})}); // 先に証明書の氏名だけを読み、印に描いてから署名する
      if(!r.error){holder=q.signer=r.name;stamp();q.stamp=png.slice(png.indexOf(',')+1);r=await api('sign',{method:'POST',body:JSON.stringify(q)});}}
    else r=await api('sign',{method:'POST',body:JSON.stringify(q)});
    if(r.error){say(r.error);if(r.left!==undefined)$('card').textContent=left(r.left);}
    else{const u=URL.createObjectURL(new Blob([Uint8Array.from(atob(r.pdf),c=>c.charCodeAt(0))],{type:'application/pdf'})),n=name.replace(/\.pdf$/i,'')+'_signed.pdf',o=$('ok');o.innerHTML='<b>署名しました</b><p></p><a></a>';const p=o.children[1],a=o.children[2],s=r.stamp,L=['署名者：'+(r.name||'（氏名を読み取れませんでした）'),'証明書の期限：'+r.until,'署名時刻（パソコンの時計）：'+r.at];
      if(s){L.push('タイムスタンプ：'+s.time,'時刻認証局：'+s.name);if(!s.trusted)L.push('※この認証局は、Windowsの信頼済み発行元までたどれませんでした。');if(Math.abs(s.gap)>60)L.push(`※パソコンの時計が認証局と約${Math.abs(s.gap)}秒ずれています。`);}else L.push('タイムスタンプ：なし');
      L.push('変更ロック：'+(q.lock?'あり':'なし'));
      p.style.whiteSpace='pre-line';p.textContent=L.join('\n');a.href=u;a.download=n;a.textContent=n+' を保存し直す';o.hidden=false;a.click();$('force').checked=false;$('card').textContent='パスワードの残り回数 5回';o.scrollIntoView({block:'nearest'});}
  }catch(e){say(e.message==='Failed to fetch'?'MynaQuill本体と通信できません。起動し直してください。':e.message);}
  busy=false;$('go').textContent='署名する';ready();};
