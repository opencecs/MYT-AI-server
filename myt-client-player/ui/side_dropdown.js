// side_dropdown.js — 通用自绘下拉组件（纯 HTML/CSS/JS，不碰 AppKit/系统菜单）。
// 背景：darwin 侧 WKWebView 的 <select> 会弹原生 NSMenu，在 Frameless 无边框
// 窗口环境下触发 NSMenuTrackingSession 事件循环崩溃（SIGSEGV）。两端统一用
// 本组件替换所有 <select>，视觉对齐侧栏 sselect（语言下拉）先例。
//
// 选项格式：{value, label, disabled?, group?}；相邻同 group 归为一个分组标题行。
// 已注册实例全局互斥：打开任一下拉会关闭其他已打开实例。
var Dropdown = (function(){
  'use strict';
  var instances = [];
  var outsideHandlerAttached = false;

  function escHtml(s){
    return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;')
      .replace(/"/g,'&quot;');
  }

  function closeOthers(self){
    instances.forEach(function(inst){
      if(inst !== self && inst.open) inst.setOpen(false);
    });
  }

  function attachOutsideHandler(){
    if(outsideHandlerAttached) return;
    outsideHandlerAttached = true;
    // mousedown 在 click 之前触发：点列表项时先于组件自身 click 落到这里，
    // 因此内部元素要放行（由列表项自己的 mousedown 处理选择）。
    document.addEventListener('mousedown', function(e){
      instances.forEach(function(inst){
        if(!inst.open) return;
        if(inst.root.contains(e.target)) return;
        inst.setOpen(false);
      });
    }, true);
    // Esc 关闭：注册在 window capture 且本脚本先于 side_api.js 加载——
    // side_api.js 的全局键捕获（非 INPUT 目标转发宿主 + stopPropagation）
    // 会吞掉 document 层按键，故必须在 window 层先拦。
    window.addEventListener('keydown', function(e){
      if(e.key !== 'Escape') return;
      var closed = false;
      instances.forEach(function(inst){
        if(inst.open){ inst.setOpen(false); closed = true; }
      });
      if(closed){ e.preventDefault(); e.stopImmediatePropagation(); }
    }, true);
  }

  function Dropdown(opts){
    // opts: {container, id?, options, value, disabled, onChange, placeholder}
    this.root = opts.container;
    this.id = opts.id || '';
    this.onChange = opts.onChange || function(){};
    this.placeholder = opts.placeholder || '';
    this.options = [];
    this.value = opts.value === undefined || opts.value === null ? '' : String(opts.value);
    this.disabled = !!opts.disabled;
    this.open = false;
    this.render();
    instances.push(this);
    attachOutsideHandler();
  }

  Dropdown.prototype.render = function(){
    this.root.className = 'dd';
    if(this.id) this.root.setAttribute('data-dd-id', this.id);
    this.root.innerHTML = '<button type="button" class="dd-btn"><span class="dd-label"></span>'
      + '<span class="dd-arrow">▾</span></button>'
      + '<div class="dd-drop" role="listbox"></div>';
    this.btn = this.root.querySelector('.dd-btn');
    this.labelEl = this.root.querySelector('.dd-label');
    this.dropEl = this.root.querySelector('.dd-drop');
    var self = this;
    this.btn.addEventListener('click', function(e){
      e.stopPropagation(); // 不落入 side.js 的 [data-act] 等委托
      if(self.disabled) return;
      self.setOpen(!self.open);
    });
    this.btn.addEventListener('keydown', function(e){
      if(e.key === 'Enter' || e.key === ' '){
        e.preventDefault();
        if(!self.disabled) self.setOpen(!self.open);
      }
      if(e.key === 'ArrowDown' && !self.open && !self.disabled){
        e.preventDefault(); self.setOpen(true);
      }
    });
    this.dropEl.addEventListener('mousedown', function(e){
      var o = e.target.closest('.dd-opt');
      if(!o || o.classList.contains('disabled')) return;
      e.preventDefault();
      var val = o.getAttribute('data-val');
      var changed = val !== self.value;
      self.value = val;
      self.setOpen(false);
      self.refresh();
      if(changed) self.onChange(val);
    });
    this.refresh();
  };

  Dropdown.prototype.setOptions = function(options){
    this.options = options || [];
    this.refresh();
  };

  Dropdown.prototype.setValue = function(value){
    this.value = value === undefined || value === null ? '' : String(value);
    this.refresh();
  };

  Dropdown.prototype.getValue = function(){
    return this.value;
  };

  Dropdown.prototype.setDisabled = function(disabled){
    this.disabled = !!disabled;
    this.refresh();
  };

  // 值不在选项里（面板重载时序兜底）时显示原值，不静默吞掉
  Dropdown.prototype.currentLabel = function(){
    var v = this.value;
    for(var i = 0; i < this.options.length; i++){
      if(String(this.options[i].value) === v) return this.options[i].label;
    }
    if(v === '') return this.placeholder;
    return v;
  };

  Dropdown.prototype.refresh = function(){
    if(this.labelEl) this.labelEl.textContent = this.currentLabel();
    if(this.btn) this.btn.classList.toggle('disabled', this.disabled);
    if(!this.dropEl) return;
    var html = '';
    var lastGroup = null;
    var self = this;
    this.options.forEach(function(opt){
      if(opt.group && opt.group !== lastGroup){
        html += '<div class="dd-group">' + escHtml(opt.group) + '</div>';
        lastGroup = opt.group;
      }
      var sel = String(opt.value) === self.value;
      html += '<div class="dd-opt' + (sel ? ' sel' : '') + (opt.disabled ? ' disabled' : '')
        + '" role="option" data-val="' + escHtml(opt.value) + '">' + escHtml(opt.label) + '</div>';
    });
    this.dropEl.innerHTML = html;
    if(this.open){
      var selEl = this.dropEl.querySelector('.dd-opt.sel');
      if(selEl && selEl.scrollIntoView) selEl.scrollIntoView({block:'nearest'});
    }
  };

  Dropdown.prototype.setOpen = function(open){
    if(open) closeOthers(this);
    if(open === this.open) return;
    this.open = open;
    this.dropEl.classList.toggle('open', open);
    this.root.classList.toggle('open', open);
    if(open){
      var selEl = this.dropEl.querySelector('.dd-opt.sel');
      if(selEl && selEl.scrollIntoView) selEl.scrollIntoView({block:'nearest'});
    }
  };

  Dropdown.prototype.destroy = function(){
    var i = instances.indexOf(this);
    if(i >= 0) instances.splice(i, 1);
    this.root.innerHTML = '';
  };

  return Dropdown;
})();

// 工厂：new Dropdown 已在构造内完成渲染与事件绑定，工厂仅是语义化入口。
function createDropdown(opts){ return new Dropdown(opts); }
