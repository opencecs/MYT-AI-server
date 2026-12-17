function doSetIPLocation(){
  if(ipLocBusy)return;
  var ip=$('#ip-input').value.trim(),lang=ipLangVal;
  if(ip&&!/^(\d{1,3}\.){3}\d{1,3}$/.test(ip)){
    $('#ip-status').textContent='IP 格式不正确';
    $('#ip-status').className='status-msg err';return;
  }
  ipLocBusy=true;
  $('#ip-btn').disabled=true;
  $('#ip-status').textContent='设置中...';
  $('#ip-status').className='status-msg';
  send({cmd:'ip_location',arg:ip,lang:lang});
}

function doSendSMS(){
  if(smsBusy)return;
  var addr=$('#sms-addr').value.trim(),body=$('#sms-body').value.trim();
  if(!addr||!body)return;
  smsBusy=true;
  $('#sms-btn').disabled=true;
  $('#sms-status').textContent='发送中...';
  $('#sms-status').className='status-msg';
  send({cmd:'send_sms',address:addr,mbody:body});
}

function doAddContact(){
  if(contactBusy)return;
  var name=$('#contact-name').value.trim(),tel=$('#contact-tel').value.trim();
  if(!name||!tel)return;
  contactBusy=true;
  $('#contact-btn').disabled=true;
  $('#contact-status').textContent='添加中...';
  $('#contact-status').className='status-msg';
  send({cmd:'add_contact',name:name,tel:tel});
}

var uploadBusy=false;
var uploadDropzone=$('#upload-dropzone');

// 读取「自动授予运行时权限」勾选（仅对 .apk 生效；上传命令统一带 autogrant 字段，Go 端按扩展名取舍）
function uploadAutoGrant(){var el=$('#upload-autogrant');return !!(el&&el.checked);}

// 读取「目标目录」输入并校验：必须 / 开头、拒绝 ..（防路径穿越），返回 null 表示校验失败。
// 空值返回 ''（未指定目标目录，Go 端保持默认 /sdcard/upload 语义）。
function uploadTargetDir(){
  var el=$('#upload-dir');
  var v=el?el.value.trim():'';
  if(!v)return '';
  if(v.charAt(0)!=='/'||v.indexOf('..')!==-1){
    $('#upload-status').textContent='目标目录必须以 / 开头且不能包含 ..';
    $('#upload-status').className='status-msg err';
    return null;
  }
  return v;
}

// updateUploadDirHints 按目标目录刷新两处上传路径文案（有自定义目录显示目标目录）。
function updateUploadDirHints(){
  var el=$('#upload-dir');
  var v=el?el.value.trim():'';
  var h1=$('#upload-hint1'),h2=$('#upload-hint2');
  if(h1)h1.textContent=v?('上传后移动到 '+v+'，APK 自动安装'):('上传路径 /sdcard/upload，APK 自动安装');
  if(h2)h2.textContent=v?('上传路径: '+v):'上传路径: /sdcard/upload';
}

// ─── 目标目录选择器（下拉浮层） ─────────────────────────────────────────
// 静态候选集（手机常用目录，动态列表拉取失败/未到达时的兜底）。
// 动态列表（MYTOS /files?list=/sdcard 一级目录）到达后合并去重重渲染。
var UPLOAD_STATIC_DIRS=['/sdcard/Download','/sdcard/Pictures','/sdcard/Movies','/sdcard/Music','/sdcard/DCIM','/sdcard/Documents','/sdcard'];
var uploadDirsLoaded=false; // 动态列表已到（避免重复请求）
var uploadDirsPending=false; // 请求在途

// renderUploadDirDrop 渲染浮层内容。dirs 为最终目录集，dyn 标记动态列表是否到达
// （决定标题文案：「获取中...」/「手机目录」）。
function renderUploadDirDrop(dirs,dyn){
  var drop=$('#upload-dir-drop');
  if(!drop)return;
  var html='<div class="dir-drop-title">'+(dyn?'手机目录':'获取中...')+'</div>';
  if(!dirs||!dirs.length){
    html+='<div class="dir-drop-empty">未能获取手机目录，可手动输入</div>';
  }else{
    for(var i=0;i<dirs.length;i++){
      html+='<div class="dir-drop-opt" data-dir="'+escHtml(dirs[i])+'" title="'+escHtml(dirs[i])+'">'+escHtml(dirs[i])+'</div>';
    }
  }
  drop.innerHTML=html;
}

// openUploadDirDrop 展开浮层：先渲染静态候选立即展示，首次再拉动态列表；
// 动态到达后（含失败空列表）合并重渲染。
function openUploadDirDrop(){
  var drop=$('#upload-dir-drop');
  if(!drop)return;
  drop.classList.add('open');
  renderUploadDirDrop(UPLOAD_STATIC_DIRS,uploadDirsLoaded);
  // 首次展开才发请求（此后动态列表已缓存于 renderUploadDirDrop 的最新渲染）
  if(!uploadDirsLoaded&&!uploadDirsPending){
    uploadDirsPending=true;
    send({cmd:'upload_pick_dirs'});
  }
}

function closeUploadDirDrop(){
  var drop=$('#upload-dir-drop');
  if(drop)drop.classList.remove('open');
}

// updateUploadDirs Go 端动态目录列表到达（空数组=拉取失败，保持静态候选）。
window.updateUploadDirs=function(dirs){
  uploadDirsPending=false;
  uploadDirsLoaded=true;
  var drop=$('#upload-dir-drop');
  if(!drop||!drop.classList.contains('open'))return; // 浮层已关：下次展开时用最新缓存
  // 合并：动态目录优先按字母序，静态候选里已有的去重
  var merged=(dirs||[]).slice();
  for(var i=0;i<UPLOAD_STATIC_DIRS.length;i++){
    if(merged.indexOf(UPLOAD_STATIC_DIRS[i])===-1)merged.push(UPLOAD_STATIC_DIRS[i]);
  }
  renderUploadDirDrop(merged,true);
};

function doUploadFile(file){
  if(uploadBusy||!file)return;
  var targetDir=uploadTargetDir();
  if(targetDir===null)return;
  // JS drop 兜底路径（仅旧 WebView2 运行时；新运行时拖放穿透宿主走流式无限制）。
  // 超大文件 FileReader/base64 可能失败——失败时引导走点击选择（任意大小）。
  uploadBusy=true;
  $('#upload-status').textContent='读取文件...';
  $('#upload-status').className='status-msg';
  $('#upload-file-row').style.display='flex';
  $('#upload-filename').textContent=file.name;
  var reader=new FileReader();
  reader.onload=function(){
    var b64=reader.result.split(',')[1];
    $('#upload-status').textContent='上传中...';
    send({cmd:'upload_file_base64',name:file.name,data:b64,autogrant:uploadAutoGrant(),targetdir:targetDir});
  };
  reader.onerror=function(){
    uploadBusy=false;
    $('#upload-status').textContent='读取文件失败，请改用点击选择上传';
    $('#upload-status').className='status-msg err';
  };
  reader.readAsDataURL(file);
}

if(uploadDropzone){
  uploadDropzone.addEventListener('dragover',function(e){
    e.preventDefault();e.stopPropagation();uploadDropzone.classList.add('dragover');
  });
  uploadDropzone.addEventListener('dragleave',function(e){
    e.preventDefault();uploadDropzone.classList.remove('dragover');
  });
  uploadDropzone.addEventListener('drop',function(e){
    e.preventDefault();e.stopPropagation();uploadDropzone.classList.remove('dragover');
    if(e.dataTransfer.files.length>0)doUploadFile(e.dataTransfer.files[0]);
  });
}

window.updateState=function(s){
  if(s.clarity!==undefined){state.clarity=s.clarity;updateClarity();}
  if(s.topmost!==undefined){state.topmost=s.topmost;updateTopmost();}
  if(s.rotated!==undefined)state.rotated=s.rotated;
  var batchChanged=false;
  if(s.ctrlList!==undefined){state.ctrlList=s.ctrlList;batchChanged=true;}
  if(s.allCtrlList!==undefined){state.allCtrlList=s.allCtrlList;batchChanged=true;}
  if(s.primaryAddr!==undefined){state.primaryAddr=s.primaryAddr;batchChanged=true;}
  if(s.selfAddr!==undefined){state.selfAddr=s.selfAddr;batchChanged=true;}
  if(s.controlled!==undefined){state.controlled=s.controlled;batchChanged=true;}
  if(batchChanged)updateBatch();
  if(s.deviceAddr!==undefined){state.deviceAddr=s.deviceAddr;updateConn();}
  if(s.connState!==undefined){state.connState=s.connState;updateConn();}
  if(s.ipLocOK!==undefined){
    ipLocBusy=false;$('#ip-btn').disabled=false;
    if(s.ipLocOK){
      $('#ip-status').textContent='设置成功';$('#ip-status').className='status-msg ok';
      lastSetIP=$('#ip-input').value;$('#ip-last').textContent=lastSetIP;$('#ip-last-row').style.display='block';
    }else{$('#ip-status').textContent=s.ipLocErr||'设置失败';$('#ip-status').className='status-msg err';}
  }
  if(s.smsOK!==undefined){
    smsBusy=false;$('#sms-btn').disabled=false;
    if(s.smsOK){$('#sms-status').textContent='发送成功';$('#sms-status').className='status-msg ok';}
    else{$('#sms-status').textContent=s.smsErr||'发送失败';$('#sms-status').className='status-msg err';}
  }
  if(s.smsEnabled!==undefined){
    var el=$('#sb-sms'),el2=$('#sb-upload');
    if(el)el.style.display=s.smsEnabled?'':'none';
    if(el2)el2.style.display=s.smsEnabled?'':'none';
    if(!s.smsEnabled&&(activeTab==='sms'||activeTab==='upload')){switchTab('clarity');showExpanded(true);}
  }
  if(s.contactOK!==undefined){
    contactBusy=false;$('#contact-btn').disabled=false;
    if(s.contactOK){
      $('#contact-status').textContent='添加成功';$('#contact-status').className='status-msg ok';
      $('#contact-name').value='';$('#contact-tel').value='';
    }else{$('#contact-status').textContent=s.contactErr||'添加失败';$('#contact-status').className='status-msg err';}
  }
  if(s.uploadDir!==undefined){
    // 面板重载后输入框重建为空，回填 Go 端持久化的目标目录（NavigationCompleted SyncState 触发）
    var dirEl=$('#upload-dir');
    if(dirEl&&document.activeElement!==dirEl)dirEl.value=s.uploadDir;
    updateUploadDirHints();
  }
  if(s.uploadFile!==undefined){
    $('#upload-file-row').style.display='flex';$('#upload-filename').textContent=s.uploadFile;
    // 非 .apk 文件置灰勾选框（APKS/XAPK 将自动打包为ZIP后上传安装，/installapks 不支持 -g）
    var ag=$('#upload-autogrant'),agRow=$('#upload-autogrant-row');
    var isApk=/\.apk$/i.test(s.uploadFile);
    if(ag){ag.disabled=!isApk;if(!isApk)ag.checked=false;}
    if(agRow)agRow.style.opacity=isApk?'':'0.45';
  }
  if(s.uploadPct!==undefined){
    // 上传/安装进度：文本状态 + 进度条都在侧边栏上传区内（无视频区 overlay）
    uploadBusy=true; // upload_file 命令路径（系统对话框）前端此前无 busy 态,收到首个进度时补上
    var bar=$('#upload-progress'),fill=$('#upload-progress-bar');
    if(bar)bar.style.display='block';
    if(fill)fill.style.width=s.uploadPct+'%';
    if(s.uploadDetail!==undefined){
      $('#upload-status').textContent=s.uploadDetail;
      $('#upload-status').className='status-msg';
    }
  }
  if(s.uploadOK!==undefined){
    uploadBusy=false;
    var pb=$('#upload-progress');
    if(pb)pb.style.display='none';
    var fb=$('#upload-progress-bar');
    if(fb)fb.style.width='0%';
    if(s.uploadOK){$('#upload-status').textContent='上传成功';$('#upload-status').className='status-msg ok';}
    else{$('#upload-status').textContent=s.uploadErr||'上传失败';$('#upload-status').className='status-msg err';}
  }
  if(s.camAvailable!==undefined){
    var camBtn=$('#sb-cam');
    if(camBtn)camBtn.style.display=s.camAvailable?'':'none';
    if(s.camAvailable){
      if(!camListLoaded){loadCameraList();}
      if(!micListLoaded){loadMicList();}
    }
  }
  if(s.camRunning!==undefined||s.camOtherInfo!==undefined){
    updateCamUI(s.camRunning,s.camOtherInfo||'');
  }
  if(s.camWhipAvailable!==undefined){
    // 宿主 WHIP 能力（whip 构建 + 启动参数启用；旧版本宿主不下发此字段，保持置灰）
    whipAvailable=s.camWhipAvailable;
    ensureTransportDD();
    applyWhipAvailability();
  }
  if(s.camSource!==undefined){
    state.camSource=s.camSource;
    // 当前源回填（伪源 value 带 "screen:" 前缀；真实摄像头按名字匹配）。
    // 面板重载后下拉重建为空，这里回填避免把正在推流的会话误判为未推流。
    var camSel=ensureCamDD();
    if(camSel&&camSel.options.length>0)ddEchoSource(camSel,s.camSource);
  }
  if(s.speakerOff!==undefined){
    var spBtn=$('#speaker-btn');
    var spStatus=$('#speaker-status');
    if(spBtn){
      if(s.speakerOff){
        spBtn.textContent='开启听筒';
        spBtn.className='accent-btn';
        if(spStatus){spStatus.textContent='已静音';spStatus.className='status-msg';}
      }else{
        spBtn.textContent='关闭听筒';
        spBtn.className='accent-btn speaker-on';
        if(spStatus){spStatus.textContent='播放中';spStatus.className='status-msg ok';}
      }
      spBtn.disabled=false;
    }
  }
  if(s.kmEnabled!==undefined){
    km.enabled=s.kmEnabled;
    kmRenderSwitch();
  }
  if(s.sidePlatform!==undefined)state.sidePlatform=s.sidePlatform;
};

document.addEventListener('dragover',function(e){e.preventDefault();});
document.addEventListener('drop',function(e){e.preventDefault();});

window.addEventListener('keydown',function(e){
  if(e.target.tagName==='INPUT'||e.target.tagName==='TEXTAREA')return;
  window.postToHost({cmd:'kbd',type:'down',key:e.key,code:e.code,ctrlKey:e.ctrlKey,shiftKey:e.shiftKey,altKey:e.altKey});
  e.stopPropagation();e.preventDefault();
},true);
window.addEventListener('keyup',function(e){
  if(e.target.tagName==='INPUT'||e.target.tagName==='TEXTAREA')return;
  window.postToHost({cmd:'kbd',type:'up',key:e.key,code:e.code,ctrlKey:e.ctrlKey,shiftKey:e.shiftKey,altKey:e.altKey});
  e.stopPropagation();e.preventDefault();
},true);

// ─── 摄像头推流 / 麦克风推流 / 听筒 ───────────────────────────────────
var camListLoaded=false;
var micListLoaded=false;
var camBusy=false;
var micBusy=false;

function loadCameraList(){
  if(camListLoaded)return;
  var dd=ensureCamDD();
  if(!dd)return;
  dd.setOptions([{value:'',label:'加载中...'}]);
  dd.setValue('');
  dd.setDisabled(true);
  send({cmd:'cam_list'});
}

function loadMicList(){
  if(micListLoaded)return;
  var dd=ensureMicDD();
  if(!dd)return;
  dd.setOptions([{value:'',label:'加载中...'}]);
  dd.setValue('');
  dd.setDisabled(true);
  send({cmd:'mic_list'});
}

// 伪源（虚拟相机）：value 用 "screen:" 前缀与真实摄像头名区分。
// 「窗口画面」(screenDevice) 选项已下架（Go 侧 captureRendererFrame 路径保留，
// 旧 camSource 值仍可回落兼容）；「电脑桌面」(screenDesktop) 一直未暴露。
var SCREEN_DESKTOP_VAL='screen:'+('screenDesktop');
// 被遮挡窗口（windows=WGC CreateForWindow / darwin=SCK 自动选窗）：
// 抓被挡住的窗口/桌面内容。windows 已由「桌面画面捕获」取代（UI 不再暴露），
// darwin 侧为 SCK 窗口捕获路的入口（见 camerapush_sck.m），仅 darwin 显示
// （state.sidePlatform 由 Go stateJSON 下发；旧播放器无此字段时回落不显示）。
var SCREEN_WINDOW_VAL='screen:'+('screenWindow');
// 桌面画面捕获（windows=WGC CreateForMonitor + WDA_EXCLUDEFROMCAPTURE /
// darwin=SCK 播放器矩形裁剪）：推流期间投屏窗口从捕获结果消失（屏幕上照常
// 可见），抓显示器合成桌面后按投屏窗口矩形裁剪 → 得到被窗口挡住的真实桌面
// 内容；输出尺寸按窗口矩形比例（不补黑边）。Win10 1903+ 且新版
// d3d11render.dll 才可用（见 camera_push_winrect.go）。限制：推流中窗口跨屏
// 移动需停推重开；窗口 resize 会触发视频路重启（约 1s 闪断）。
var SCREEN_WINDOW_RECT_VAL='screen:'+('screenWindowRect');

function isPseudoSource(val){return val&&val.indexOf('screen:')===0;}
function pseudoSrc(val){return val.substring(7);}

// ─── 自绘下拉实例（替代 <select>：darwin WKWebView 原生菜单在 Frameless 窗口崩溃） ───
// 组件在 side_dropdown.js（先于本文件加载）；id 沿用原 select，宿主 Eval 回调签名不变。
var camDD=null, micDD=null;
var transportDD=null;        // 传输方式下拉（TCP/WHIP，chrome/WebView 侧边栏专属）
var whipAvailable=null;      // 宿主 WHIP 能力（state.camWhipAvailable；null=旧版本宿主未下发，按不可用处理）

// ensureTransportRow 动态注入「传输」字段行（side_body.html 静态结构未加行，
// 这里在麦克风行后、开始推流按钮行前插入，保持现有 field-row 风格）。
function ensureTransportRow(){
  var el=$('#transport-select');
  if(el)return el;
  var micRow=$('#mic-select')?$('#mic-select').closest('.field-row'):null;
  if(!micRow||!micRow.parentNode)return null;
  var row=document.createElement('div');
  row.className='field-row';
  row.innerHTML='<div class="field-label">传输</div><div id="transport-select"></div>';
  micRow.parentNode.insertBefore(row,micRow.nextSibling);
  return $('#transport-select');
}

function ensureTransportDD(){
  if(transportDD||!window.createDropdown) return transportDD;
  var el=ensureTransportRow();
  if(!el) return null;
  transportDD=createDropdown({container:el,
    options:[{value:'',label:'TCP'},{value:'whip',label:'WHIP'}],
    value:'',placeholder:'TCP'});
  applyWhipAvailability();
  return transportDD;
}

// applyWhipAvailability WHIP 选项可用性同步：默认保持 TCP，WHIP 可用时放开供手动选择；
// 宿主未配置 WHIP 端口时 WHIP 置灰并回落 TCP。
function applyWhipAvailability(){
  if(!transportDD)return;
  var ok=whipAvailable===true;
  transportDD.setOptions([
    {value:'',label:'TCP'},
    {value:'whip',label:'WHIP'+(ok?'':'（未启用）'),disabled:!ok}
  ]);
  var row=transportDD.root.closest('.field-row');
  if(row)row.title=ok?'':'当前容器未配置 WHIP 端口（10006/10007），推流将走 TCP';
  if(!ok&&transportDD.getValue()==='whip'){
    transportDD.setValue('');
  }
}

function ensureCamDD(){
  if(camDD||!window.createDropdown) return camDD;
  var el=$('#cam-select');
  if(!el) return null;
  camDD=createDropdown({container:el,options:[{value:'',label:'加载中...'}],
    value:'',disabled:true,placeholder:'加载中...'});
  return camDD;
}

function ensureMicDD(){
  if(micDD||!window.createDropdown) return micDD;
  var el=$('#mic-select');
  if(!el) return null;
  micDD=createDropdown({container:el,options:[{value:'',label:'不推音频'}],
    value:'',disabled:true,placeholder:'不推音频'});
  return micDD;
}

// ddEchoSource 回填当前推流源：仅当值在选项里才回填（与原 select 按 value 匹配
// selectedIndex 的语义一致——匹配不到保持原样，避免把无效值静默固化）。
function ddEchoSource(sel,src){
  var curVal=isPseudoSource(src)?src:'screen:'+src;
  var found=sel.options.some(function(o){return String(o.value)===curVal;});
  if(found) sel.setValue(curVal);
}

window.updateCameraList=function(cameras){
  camListLoaded=true;
  var dd=ensureCamDD();
  if(!dd)return;
  var opts=[{value:'',label:'不推视频'}];
  // 扫码伪源组：「桌面画面捕获」全平台（WGC monitor + WDA 隐身投屏窗口 /
  // darwin SCK 播放器矩形裁剪）；「窗口捕获」（screenWindow，SCK 自动选窗）
  // 仅 darwin 显示——windows 侧已由「桌面画面捕获」取代（UI 下架）。
  if(state.sidePlatform==='darwin'){
    opts.push({value:SCREEN_WINDOW_VAL,label:'窗口捕获',group:'扫码源（虚拟相机）'});
  }
  opts.push({value:SCREEN_WINDOW_RECT_VAL,label:'桌面画面捕获',group:'扫码源（虚拟相机）'});
  if(cameras&&cameras.length>0){
    cameras.forEach(function(name){
      opts.push({value:name,label:name,group:'摄像头'});
    });
  }
  dd.setOptions(opts);
  dd.setDisabled(false);
  // 回显当前推流源（面板重载后下拉重置为空，按值回填避免再发消息误停推流）。
  // 伪源 value 带 "screen:" 前缀；camSource 是纯源名（screenDevice 等），
  // 伪源统一拼 "screen:" 前缀后与选项匹配；真实摄像头按名字匹配。
  // cam_list 响应到达晚于 updateState 时由此兜底（state.camSource 已被 updateState 记录）。
  if(state.camSource)ddEchoSource(dd,state.camSource);
  var btn=$('#cam-btn');if(btn)btn.disabled=false;
};

window.updateMicList=function(mics){
  micListLoaded=true;
  var dd=ensureMicDD();
  if(!dd)return;
  if(!mics||mics.length===0){
    dd.setOptions([{value:'',label:'未找到麦克风'}]);
    dd.setValue('');
    dd.setDisabled(true);
    var btn=$('#mic-btn');if(btn)btn.disabled=true;
    return;
  }
  var opts=mics.map(function(name){return {value:name,label:name};});
  dd.setOptions(opts);
  dd.setDisabled(false);
  var btn=$('#mic-btn');if(btn)btn.disabled=false;
};

function updateCamUI(running,otherInfo){
  var btn=$('#cam-btn');
  var status=$('#cam-status');
  if(!btn)return;
  if(running){
    btn.textContent='停止推流';
    btn.className='accent-btn cam-stop';
    btn.disabled=false;
    if(status){status.textContent='推流中';status.className='status-msg ok';}
  }else if(otherInfo){
    btn.textContent='切换到此设备';
    btn.className='accent-btn cam-switch';
    btn.disabled=false;
    if(status){status.textContent='正在推流到 '+otherInfo;status.className='status-msg';}
  }else{
    btn.textContent='开始推流';
    btn.className='accent-btn';
    btn.disabled=false;
    if(status){status.textContent='';status.className='status-msg';}
  }
}

function doToggleCameraPush(){
  if(camBusy)return;
  camBusy=true;
  var btn=$('#cam-btn');
  var camDD2=ensureCamDD();
  var micDD2=ensureMicDD();
  if(!btn)return;
  var action='cam_start';
  if(btn.classList.contains('cam-stop')){
    action='cam_stop';
  }else if(btn.classList.contains('cam-switch')){
    action='cam_switch';
  }
  var camName=camDD2?camDD2.getValue():'';
  var micName=micDD2?micDD2.getValue():'';
  var msg={cmd:action,arg:camName,mic:micName};
  if(isPseudoSource(camName)){
    msg.arg='';            // 伪源不携带摄像头名
    msg.src=pseudoSrc(camName);
  }
  // 传输方式：选了 WHIP 且宿主能力可用才携带（置灰态选不上；TCP 缺省不发，Go 侧按 TLV 处理）
  var tDD=ensureTransportDD();
  if(tDD&&tDD.getValue()==='whip'&&whipAvailable===true){
    msg.transport='whip';
  }
  send(msg);
  setTimeout(function(){camBusy=false;},500);
}
