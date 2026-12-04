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
  var dropzone = document.getElementById('dropzone');
  if (dropzone) {
    initUpload(dropzone);
  }

  function initUpload(zone) {
    var courseId = zone.dataset.courseId;
    var fileInput = document.getElementById('fileInput');
    var list = document.getElementById('uploadList');
    var queue = [];
    var running = false;
    var uploadedIds = [];

    zone.addEventListener('click', function () { fileInput.click(); });

    ['dragenter', 'dragover'].forEach(function (ev) {
      zone.addEventListener(ev, function (e) {
        e.preventDefault();
        zone.classList.add('drag');
      });
    });
    ['dragleave', 'drop'].forEach(function (ev) {
      zone.addEventListener(ev, function (e) {
        e.preventDefault();
        zone.classList.remove('drag');
      });
    });
    zone.addEventListener('drop', function (e) {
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
          + '&filename=' + encodeURIComponent(file.name);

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

  /* ---------------- 删除确认 ---------------- */
  document.addEventListener('submit', function (e) {
    var form = e.target;
    if (form.dataset.confirm && !window.confirm(form.dataset.confirm)) {
      e.preventDefault();
    }
  });

  /* ---------------- 任务批量选择 ---------------- */
  (function batchSelect() {
    var all = document.querySelector('[data-check-all]');
    if (!all) return;

    var sel = all.dataset.checkAll;
    var hint = document.querySelector('[data-batch-hint]');

    function boxes() {
      return Array.prototype.slice.call(document.querySelectorAll(sel));
    }

    function checkedCount() {
      return boxes().filter(function (b) { return b.checked; }).length;
    }

    function update() {
      var n = checkedCount();
      var total = boxes().length;
      if (hint) {
        hint.textContent = n ? '已选中 ' + n + ' 个任务' : '选中后可以批量暂停或删除';
      }
      all.checked = n > 0 && n === total;
    }

    all.addEventListener('change', function () {
      boxes().forEach(function (b) { b.checked = all.checked; });
      update();
    });

    document.addEventListener('change', function (e) {
      if (e.target.classList && e.target.classList.contains('lesson-check')) update();
    });

    // 供按钮的 onclick 调用
    window.requireSelection = function () {
      if (checkedCount() > 0) return true;
      alert('请先勾选要操作的任务');
      return false;
    };

    window.confirmBatchDelete = function () {
      var n = checkedCount();
      if (!n) {
        alert('请先勾选要操作的任务');
        return false;
      }
      return confirm('确定删除选中的 ' + n + ' 个任务？视频文件会一并删除。');
    };
  })();

  /* ---------------- 有任务在跑时自动刷新进度 ---------------- */
  // 只在小节管理页生效，并且用户正在输入或已勾选任务时不打断
  (function autoRefresh() {
    if (!document.getElementById('uploadList')) return;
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
