(function () {
  'use strict';

  /* ---------------- 主题切换 ---------------- */
  var root = document.documentElement;
  var themeBtn = document.getElementById('themeToggle');
  if (themeBtn) {
    themeBtn.addEventListener('click', function () {
      var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      root.setAttribute('data-theme', next);
      try { localStorage.setItem('theme', next); } catch (e) {}
    });
  }

  /* ---------------- 播放器 ---------------- */
  var player = document.getElementById('player');
  if (player) {
    setupPlayer(player);
  }

  function setupPlayer(video) {
    var lessonId = Number(video.dataset.lessonId || 0);
    var resumeAt = Number(video.dataset.resumeAt || 0);
    var duration = Number(video.dataset.duration || 0);
    var lastSent = 0;
    var resumed = false;

    // 续播：位置太靠前或已接近结尾就不打扰
    video.addEventListener('loadedmetadata', function () {
      if (resumed) return;
      resumed = true;
      var total = video.duration || duration;
      if (resumeAt > 8 && total > 0 && resumeAt < total * 0.95) {
        video.currentTime = resumeAt;
        showToast('已为你续播到 ' + fmtTime(resumeAt));
      }
    });

    // 每 5 秒记一次进度
    video.addEventListener('timeupdate', function () {
      if (!lessonId || video.paused) return;
      var now = Date.now();
      if (now - lastSent < 5000) return;
      lastSent = now;
      sendProgress(lessonId, video.currentTime, video.duration, false);
    });

    video.addEventListener('pause', function () {
      if (lessonId) sendProgress(lessonId, video.currentTime, video.duration, false);
    });

    video.addEventListener('ended', function () {
      if (lessonId) sendProgress(lessonId, video.currentTime, video.duration, true);
      var next = document.getElementById('nextLessonBtn');
      if (next && next.dataset.href) {
        showToast('本节已看完，3 秒后进入下一节…');
        setTimeout(function () { location.href = next.dataset.href; }, 3000);
      }
    });

    // 关闭页面前兜底保存
    window.addEventListener('pagehide', function () {
      if (!lessonId || !video.duration) return;
      var body = JSON.stringify({
        lesson_id: lessonId,
        position: video.currentTime,
        duration: video.duration
      });
      if (navigator.sendBeacon) {
        navigator.sendBeacon('/api/progress', new Blob([body], { type: 'application/json' }));
      }
    });

    // 倍速
    var speedWrap = document.getElementById('speedGroup');
    if (speedWrap) {
      speedWrap.addEventListener('click', function (e) {
        var btn = e.target.closest('.speed-btn');
        if (!btn) return;
        video.playbackRate = Number(btn.dataset.speed);
        Array.prototype.forEach.call(speedWrap.children, function (b) {
          b.classList.toggle('on', b === btn);
        });
        try { localStorage.setItem('speed', btn.dataset.speed); } catch (err) {}
      });
      var saved = null;
      try { saved = localStorage.getItem('speed'); } catch (e) {}
      if (saved) {
        video.playbackRate = Number(saved);
        Array.prototype.forEach.call(speedWrap.children, function (b) {
          b.classList.toggle('on', b.dataset.speed === saved);
        });
      }
    }

    // 快捷键
    document.addEventListener('keydown', function (e) {
      var tag = (e.target.tagName || '').toLowerCase();
      if (tag === 'input' || tag === 'textarea' || tag === 'select') return;
      switch (e.key) {
        case ' ':
          e.preventDefault();
          video.paused ? video.play() : video.pause();
          break;
        case 'ArrowLeft':
          e.preventDefault();
          video.currentTime = Math.max(0, video.currentTime - 5);
          break;
        case 'ArrowRight':
          e.preventDefault();
          video.currentTime = Math.min(video.duration || 0, video.currentTime + 5);
          break;
        case 'ArrowUp':
          e.preventDefault();
          video.volume = Math.min(1, video.volume + 0.1);
          break;
        case 'ArrowDown':
          e.preventDefault();
          video.volume = Math.max(0, video.volume - 0.1);
          break;
        case 'f':
        case 'F':
          if (document.fullscreenElement) document.exitFullscreen();
          else if (video.requestFullscreen) video.requestFullscreen();
          break;
      }
    });
  }

  function sendProgress(lessonId, position, duration, force) {
    var body = JSON.stringify({
      lesson_id: lessonId,
      position: position,
      duration: duration || 0
    });
    fetch('/api/progress', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: body,
      keepalive: true
    }).catch(function () {});
    if (force) {
      // 结束时把侧栏该节标记为已完成
      var active = document.querySelector('.chapter.active');
      if (active) active.classList.add('done');
    }
  }

  function fmtTime(s) {
    s = Math.max(0, Math.floor(s));
    var m = Math.floor(s / 60);
    var sec = s % 60;
    return m + ':' + (sec < 10 ? '0' + sec : sec);
  }

  /* ---------------- 轻提示 ---------------- */
  var toastTimer = null;
  function showToast(text) {
    var el = document.getElementById('toast');
    if (!el) {
      el = document.createElement('div');
      el.id = 'toast';
      el.style.cssText = [
        'position:fixed', 'left:50%', 'bottom:32px', 'transform:translateX(-50%) translateY(12px)',
        'background:rgba(20,20,26,.92)', 'color:#fff', 'padding:9px 16px', 'border-radius:8px',
        'font-size:13.5px', 'z-index:999', 'opacity:0', 'transition:all .25s cubic-bezier(.16,1,.3,1)',
        'pointer-events:none', 'backdrop-filter:blur(8px)'
      ].join(';');
      document.body.appendChild(el);
    }
    el.textContent = text;
    requestAnimationFrame(function () {
      el.style.opacity = '1';
      el.style.transform = 'translateX(-50%) translateY(0)';
    });
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      el.style.opacity = '0';
      el.style.transform = 'translateX(-50%) translateY(12px)';
    }, 2600);
  }

  /* ---------------- 上传 ---------------- */
  // 课程页每个阶段卡片都是一个独立的上传区，各自把自己收到的文件传到对应阶段
  Array.prototype.forEach.call(document.querySelectorAll('[data-upload-zone]'), function (zone) {
    initUpload(zone);
  });

  function initUpload(zone) {
    var courseId = zone.dataset.courseId;
    var stageId = zone.dataset.stageId || '0';
    var fileInput = zone.querySelector('input[type=file]');
    var list = zone.querySelector('.upload-list');
    var trigger = zone.querySelector('[data-upload-trigger]');
    if (!fileInput || !list) return;

    var queue = [];
    var running = false;
    var uploadedIds = [];

    // 阶段卡片头部和空状态里都可能有「上传视频」按钮
    Array.prototype.forEach.call(zone.querySelectorAll('[data-upload-trigger]'), function (btn) {
      btn.addEventListener('click', function () { fileInput.click(); });
    });

    ['dragenter', 'dragover'].forEach(function (ev) {
      zone.addEventListener(ev, function (e) {
        e.preventDefault();
        zone.classList.add('drag');
      });
    });
    zone.addEventListener('dragleave', function (e) {
      if (!zone.contains(e.relatedTarget)) zone.classList.remove('drag');
    });
    zone.addEventListener('drop', function (e) {
      e.preventDefault();
      zone.classList.remove('drag');
      enqueue(Array.prototype.slice.call(e.dataTransfer.files));
    });
    fileInput.addEventListener('change', function () {
      enqueue(Array.prototype.slice.call(fileInput.files));
      fileInput.value = '';
    });

    function enqueue(files) {
      files.filter(isVideo).forEach(function (f) {
        queue.push(f);
        addRow(f);
      });
      pump();
    }

    function isVideo(f) {
      var ext = (f.name.split('.').pop() || '').toLowerCase();
      return ['mp4', 'm4v', 'mkv', 'mov', 'avi', 'webm', 'flv', 'wmv', 'ts', 'mpg', 'mpeg', 'm2ts'].indexOf(ext) >= 0;
    }

    function addRow(file) {
      var row = document.createElement('div');
      row.className = 'upload-item';
      var name = document.createElement('div');
      name.className = 'upload-name';
      name.textContent = file.name;
      var track = document.createElement('div');
      track.className = 'upload-track';
      var bar = document.createElement('span');
      bar.style.width = '0%';
      track.appendChild(bar);
      var pct = document.createElement('div');
      pct.className = 'upload-pct';
      pct.textContent = '等待';
      row.appendChild(name);
      row.appendChild(track);
      row.appendChild(pct);
      list.appendChild(row);
      row._bar = bar;
      row._pct = pct;
      file._row = row;
    }

    function pump() {
      if (running) return;
      var file = queue.shift();
      if (!file) {
        if (uploadedIds.length) {
          setTimeout(function () { location.reload(); }, 1200);
        }
        return;
      }
      running = true;
      doUpload(file).finally(function () {
        running = false;
        pump();
      });
    }

    function doUpload(file) {
      return new Promise(function (resolve) {
        var title = file.name.replace(/\.[^.]+$/, '');
        var url = '/admin/courses/' + courseId + '/upload'
          + '?title=' + encodeURIComponent(title)
          + '&filename=' + encodeURIComponent(file.name)
          + '&stage=' + encodeURIComponent(stageId);

        var xhr = new XMLHttpRequest();
        xhr.open('POST', url);
        xhr.upload.onprogress = function (e) {
          if (!e.lengthComputable) return;
          var p = Math.round(e.loaded / e.total * 100);
          file._row._bar.style.width = p + '%';
          file._row._pct.textContent = p + '%';
        };
        xhr.onload = function () {
          if (xhr.status === 200) {
            var res = {};
            try { res = JSON.parse(xhr.responseText); } catch (e) {}
            if (res.ok) {
              file._row._bar.style.width = '100%';
              file._row._pct.textContent = '转码中';
              uploadedIds.push(res.id);
              watchStatus(res.id, file._row);
            } else {
              fail(file._row, res.error || '上传失败');
            }
          } else {
            var msg = '上传失败';
            try { msg = JSON.parse(xhr.responseText).error || msg; } catch (e) {}
            fail(file._row, msg);
          }
          resolve();
        };
        xhr.onerror = function () {
          fail(file._row, '网络中断');
          resolve();
        };
        xhr.send(file);
      });
    }

    function watchStatus(id, row) {
      var tries = 0;
      var timer = setInterval(function () {
        tries++;
        if (tries > 900) { clearInterval(timer); fail(row, '转码超时'); return; }
        fetch('/admin/status/' + id)
          .then(function (r) { return r.json(); })
          .then(function (d) {
            if (d.status === 'ready') {
              clearInterval(timer);
              row._pct.textContent = '完成';
              row._bar.style.background = 'var(--success)';
            } else if (d.status === 'failed') {
              clearInterval(timer);
              fail(row, '转码失败');
            } else {
              var labels = {
                queued: '待下载',
                downloading: '下载中',
                pending: '排队中',
                processing: '转码中'
              };
              row._pct.textContent = labels[d.status] || d.status;
            }
          })
          .catch(function () {});
      }, 2000);
    }

    function fail(row, msg) {
      row._pct.textContent = '失败';
      row._pct.style.color = 'var(--danger)';
      row._bar.style.background = 'var(--danger)';
      row._bar.style.width = '100%';
      row.title = msg;
      showToast(msg);
    }
  }

  /* ---------------- 阶段拖拽排序 ---------------- */
  // 鼠标和触屏都走 pointer 事件：按住卡片左上角的手柄拖动，
  // 拖动过程中实时换位，松手后把新顺序存到服务端。
  (function initStageSort() {
    var list = document.querySelector('[data-stage-list]');
    if (!list) return;

    var courseId = list.dataset.courseId;
    var dragCard = null;
    var startY = 0;
    var moved = false;
    var dirty = false;

    function sortableCards() {
      return Array.prototype.slice.call(list.querySelectorAll('[data-sortable]'));
    }

    // 顺序变了就把左边的序号重排一遍
    function renumber() {
      sortableCards().forEach(function (card, i) {
        var badge = card.querySelector('.stage-index');
        if (badge) badge.textContent = i + 1;
      });
    }

    // 拖动中的卡片自己也在鼠标下面，所以要跳过它再找目标
    function cardUnder(x, y) {
      var stack = document.elementsFromPoint ? document.elementsFromPoint(x, y) : [document.elementFromPoint(x, y)];
      for (var i = 0; i < stack.length; i++) {
        var el = stack[i];
        if (!el || !el.closest) continue;
        var card = el.closest('[data-sortable]');
        if (card && card !== dragCard) return card;
      }
      return null;
    }

    list.addEventListener('pointerdown', function (e) {
      var handle = e.target.closest ? e.target.closest('[data-drag-handle]') : null;
      if (!handle) return;
      dragCard = handle.closest('[data-sortable]');
      if (!dragCard) return;

      e.preventDefault();
      startY = e.clientY;
      moved = false;
      dragCard.classList.add('is-dragging');
      document.body.classList.add('is-sorting');
      try { handle.setPointerCapture(e.pointerId); } catch (err) {}
    });

    list.addEventListener('pointermove', function (e) {
      if (!dragCard) return;
      if (!moved && Math.abs(e.clientY - startY) < 4) return;
      moved = true;

      var over = cardUnder(e.clientX, e.clientY);
      if (!over) return;

      var rect = over.getBoundingClientRect();
      if (e.clientY > rect.top + rect.height / 2) {
        if (over.nextElementSibling !== dragCard) {
          list.insertBefore(dragCard, over.nextElementSibling);
          dirty = true;
        }
      } else if (over !== dragCard.nextElementSibling) {
        list.insertBefore(dragCard, over);
        dirty = true;
      }
      renumber();
    });

    function finish() {
      if (!dragCard) return;
      dragCard.classList.remove('is-dragging');
      document.body.classList.remove('is-sorting');
      dragCard = null;
      moved = false;
      if (!dirty) return;
      dirty = false;

      var ids = sortableCards().map(function (c) { return c.dataset.stageId; }).join(',');
      fetch('/admin/stages/reorder', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: 'course_id=' + encodeURIComponent(courseId) + '&ids=' + encodeURIComponent(ids)
      }).then(function (r) { return r.json(); }).then(function (d) {
        if (!d.ok) throw new Error(d.error || 'save failed');
        showToast('阶段顺序已更新');
      }).catch(function () {
        showToast('顺序没保存成功，正在重新加载');
        setTimeout(function () { location.reload(); }, 900);
      });
    }

    list.addEventListener('pointerup', finish);
    list.addEventListener('pointercancel', finish);
  })();

  /* ---------------- 点标题直接改阶段名称 ---------------- */
  // 标题本身就是入口：点一下变输入框，回车保存、Esc 取消、失焦也算保存。
  (function initStageTitleEdit() {
    var titles = document.querySelectorAll('[data-stage-title]');
    if (!titles.length) return;

    function syncRenamePanel(titleEl, text) {
      var card = titleEl.closest('.stage-card');
      if (!card) return;
      var input = card.querySelector('.stage-rename input[name="title"]');
      if (input) input.value = text;
      var delForm = card.querySelector('form[data-confirm]');
      if (delForm) delForm.dataset.confirm = delForm.dataset.confirm.replace(/\u300c[^\u300d]*\u300d/, '\u300c' + text + '\u300d');
    }

    Array.prototype.forEach.call(titles, function (titleEl) {
      titleEl.addEventListener('click', function () {
        if (titleEl.classList.contains('is-editing')) return;
        var old = (titleEl.textContent || '').trim();
        var input = document.createElement('input');
        input.className = 'stage-title-input';
        input.type = 'text';
        input.value = old;
        input.maxLength = 60;
        input.setAttribute('aria-label', '阶段名称');

        titleEl.classList.add('is-editing');
        titleEl.textContent = '';
        titleEl.appendChild(input);
        input.focus();
        input.select();

        var done = false;
        function stop(save) {
          if (done) return;
          done = true;
          var next = (input.value || '').trim();
          titleEl.classList.remove('is-editing');
          titleEl.textContent = next || old;
          if (!save || !next || next === old) return;

          fetch(titleEl.dataset.renameUrl, {
            method: 'POST',
            headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
            body: 'title=' + encodeURIComponent(next)
          }).then(function (r) {
            if (!r.ok) throw new Error('rename failed');
            syncRenamePanel(titleEl, next);
            showToast('阶段名称已更新');
          }).catch(function () {
            titleEl.textContent = old;
            showToast('改名没成功，请重试');
          });
        }

        input.addEventListener('keydown', function (e) {
          if (e.isComposing) return; // 中文输入法选词时的回车不算保存
          if (e.key === 'Enter') {
            e.preventDefault();
            stop(true);
          } else if (e.key === 'Escape') {
            e.preventDefault();
            stop(false);
          }
        });
        input.addEventListener('blur', function () { stop(true); });
      });
    });
  })();

  /* ---------------- 勾选与表单提交 ---------------- */
  // 统一的勾选契约：
  //   主控框  <input type="checkbox" data-check-all="CSS选择器">（不带 name，避免被提交）
  //   行勾选  被该选择器命中的 checkbox，最近的 tr / .pan-item 会加上 .is-selected
  //   提示    [data-batch-hint]（空态文案取自 data-batch-empty）
  function masters() {
    return Array.prototype.slice.call(document.querySelectorAll('[data-check-all]'));
  }

  // 主控框只管自己那块区域：有 [data-check-scope] 祖先就只在里面找，
  // 否则退回整页（网盘工具栏那种一个列表一个主控框的场景）。
  function scopeOf(master) {
    return (master && master.closest('[data-check-scope]')) || document;
  }

  // 每次都实时查询，避免列表重渲染后拿到已脱离文档的旧节点
  function boxesOf(master) {
    var sel = master && master.dataset.checkAll;
    return sel ? Array.prototype.slice.call(scopeOf(master).querySelectorAll(sel)) : [];
  }

  function selectedCount() {
    var n = 0;
    masters().forEach(function (m) {
      boxesOf(m).forEach(function (b) { if (b.checked) n++; });
    });
    return n;
  }

  // 提示文案优先找同一工具栏里的那一个
  function hintOf(master) {
    var scope = master.closest('.batch-bar') || master.closest('.pan-toolbar');
    var hint = scope && scope.querySelector('[data-batch-hint]');
    return hint || document.querySelector('[data-batch-hint]');
  }

  function refreshGroup(master) {
    var boxes = boxesOf(master);
    var total = boxes.length;
    var n = 0;

    boxes.forEach(function (b) {
      if (b.checked) n++;
      var row = b.closest('tr') || b.closest('.pan-item');
      if (row) row.classList.toggle('is-selected', b.checked);
    });

    master.checked = n > 0 && n === total;
    master.indeterminate = n > 0 && n < total;

    var wrap = master.closest('.check-field');
    if (wrap) wrap.classList.toggle('is-on', n > 0);

    // 一个页面可能有多个主控框（每个阶段一个），提示里要写全页的总数
    var hint = hintOf(master);
    if (hint) {
      var empty = hint.dataset.batchEmpty || '勾选后可批量操作';
      var picked = masters().length > 1 ? selectedCount() : n;
      hint.textContent = picked ? '已选中 ' + picked + ' 个' : empty;
      hint.classList.toggle('is-on', picked > 0);
    }

    return n;
  }

  function refreshSelection() {
    masters().forEach(refreshGroup);
  }

  // 主控框与行勾选都在 document 上委托：页面局部更新后依然有效
  document.addEventListener('change', function (e) {
    var t = e.target;
    if (!t || t.type !== 'checkbox') return;

    var list = masters();
    if (!list.length) return;

    var hit = false;
    list.forEach(function (m) {
      if (t === m) {
        hit = true;
        var next = m.checked;
        boxesOf(m).forEach(function (b) { b.checked = next; });
        return;
      }
      if (t.matches && t.matches(m.dataset.checkAll)) hit = true;
    });

    if (hit) refreshSelection();
  });

  // 提交前：data-need-selection 校验是否有勾选，data-confirm[-selection] 做二次确认（{n} 会替换为数量）
  document.addEventListener('submit', function (e) {
    var form = e.target;
    var btn = e.submitter;
    if (!btn) {
      var active = document.activeElement;
      if (active && active.tagName === 'BUTTON' && active.form === form) btn = active;
    }

    var needPick = form.hasAttribute('data-need-selection') ||
      (btn && btn.hasAttribute('data-need-selection'));
    // 批量换阶段：还要选一个目标阶段，空值代表没选
    var needStage = btn && btn.hasAttribute('data-need-stage');
    var confirmText = (btn && btn.dataset.confirmSelection) || form.dataset.confirm || '';
    if (!needPick && !needStage && !confirmText) return;

    var n = selectedCount();
    if (needPick && !n) {
      e.preventDefault();
      showToast('请先勾选要操作的项目');
      return;
    }
    if (needStage) {
      // 下拉在工具栏里，靠 form 属性挂到表单上，所以从文档里找
      var stageSel = document.querySelector('[data-batch-stage]');
      if (!stageSel || stageSel.value === '') {
        e.preventDefault();
        showToast('请先选择要移动到的阶段');
        return;
      }
    }
    if (confirmText) {
      confirmText = confirmText.replace(/\{n\}/g, String(n));
      if (!window.confirm(confirmText)) e.preventDefault();
    }
  });

  refreshSelection();

  /* ---------------- 有任务在跑时自动刷新进度 ---------------- */
  // 只在小节管理页生效，并且用户正在输入或已勾选任务时不打断
  (function autoRefresh() {
    if (!document.querySelector('[data-upload-zone]')) return;
    var running = document.querySelector('.badge-downloading, .badge-queued, .badge-processing, .badge-pending');
    if (!running) return;
    setInterval(function () {
      var el = document.activeElement;
      if (el && /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName)) return;
      // 正在勾选任务时别刷新，否则选择会丢
      if (document.querySelectorAll('.lesson-check:checked').length > 0) return;
      location.reload();
    }, 5000);
  })();
})();
