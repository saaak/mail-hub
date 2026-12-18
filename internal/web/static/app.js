(() => {
  'use strict';

  const state = {
    tab: 'inbox',
    accounts: [],
    channels: [],
    captureChannels: [],
    captureInfo: null,
    settings: {},
    messages: [],
    mailbox: 'all',
    selectedID: null,
    currentMessage: null,
    modalOpen: false,
    editingAccount: null,
    editingChannel: null,
  };

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  function esc(v) {
    return String(v == null ? '' : v).replace(/[&<>"']/g, (c) => ESC[c]);
  }

  function fmtTime(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (isNaN(d.getTime())) return iso;
    return d.toLocaleString('zh-CN', {
      year: 'numeric', month: '2-digit', day: '2-digit',
      hour: '2-digit', minute: '2-digit', hour12: false,
    });
  }

  let toastTimer = null;
  function toast(message, isError = false) {
    const el = $('#toast');
    el.textContent = message;
    el.className = 'toast' + (isError ? ' error' : '');
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, isError ? 5000 : 2600);
  }

  const COPY_ICON = '<svg viewBox="0 0 24 24" width="17" height="17" aria-hidden="true"><path fill="currentColor" d="M16 1H4a2 2 0 0 0-2 2v14h2V3h12V1zm3 4H8a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2zm0 16H8V7h11v14z"/></svg>';
  const CHECK_ICON = '<svg viewBox="0 0 24 24" width="17" height="17" aria-hidden="true"><path fill="currentColor" d="M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4z"/></svg>';

  // Works on plain http (LAN access) too: navigator.clipboard needs a secure
  // context, so fall back to a temporary textarea + execCommand.
  async function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch { /* fall through to the legacy path */ }
    }
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '0';
    ta.style.left = '-9999px';
    ta.style.opacity = '0';
    ta.style.fontSize = '16px';
    document.body.appendChild(ta);
    let ok = false;
    try {
      ta.focus();
      ta.select();
      ta.setSelectionRange(0, text.length);
      ok = document.execCommand('copy');
    } catch {
      ok = false;
    }
    document.body.removeChild(ta);
    return ok;
  }

  function flashCopied(btn) {
    if (!btn) return;
    const original = btn.innerHTML;
    btn.classList.add('copied');
    btn.innerHTML = CHECK_ICON;
    clearTimeout(btn._copyTimer);
    btn._copyTimer = setTimeout(() => {
      btn.classList.remove('copied');
      btn.innerHTML = original;
    }, 1500);
  }

  async function api(method, path, body) {
    const opts = { method, headers: {}, credentials: 'same-origin' };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(path, opts);
    const text = await res.text();
    let data = null;
    if (text) {
      try { data = JSON.parse(text); } catch { data = { raw: text }; }
    }
    if (!res.ok) {
      throw new Error((data && (data.error || data.message)) || ('HTTP ' + res.status));
    }
    return data;
  }

  /* ---------------- modal ---------------- */

  function openModal(title, html) {
    $('#modal-title').textContent = title;
    $('#modal-body').innerHTML = html;
    $('#modal').hidden = false;
    state.modalOpen = true;
  }

  function closeModal() {
    $('#modal').hidden = true;
    $('#modal-body').innerHTML = '';
    state.modalOpen = false;
    state.editingAccount = null;
    state.editingChannel = null;
    if (location.search) {
      history.replaceState(null, '', location.pathname);
    }
  }

  /* ---------------- inbox ---------------- */

  async function loadInbox(silent = false) {
    try {
      const params = new URLSearchParams();
      params.set('limit', '200');
      const q = $('#inbox-search').value.trim();
      if (q) params.set('q', q);
      if (state.mailbox === 'capture') {
        params.set('account_id', '0');
      } else if (state.mailbox !== 'all') {
        params.set('account_id', state.mailbox);
      }
      const data = await api('GET', '/api/messages?' + params.toString());
      state.messages = data.items || [];
      renderInbox();
    } catch (err) {
      if (!silent) toast(err.message, true);
    }
  }

  function renderSidebar() {
    const box = $('#mail-sidebar');
    if (!box) return;
    if (state.mailbox !== 'all' && state.mailbox !== 'capture') {
      const exists = state.accounts.some((a) => String(a.id) === String(state.mailbox));
      if (!exists) state.mailbox = 'all';
    }
    const item = (key, label, badge) => `
      <button type="button" class="side-item ${String(state.mailbox) === String(key) ? 'active' : ''}" data-mailbox="${esc(key)}">
        <span class="side-name">${esc(label)}</span>
        ${badge || ''}
      </button>`;
    const rows = [];
    rows.push(item('all', '全部邮件'));
    rows.push('<div class="side-heading">邮箱</div>');
    rows.push(item('capture', '内网捕获', '<span class="badge smtp">内网</span>'));
    for (const a of state.accounts) {
      rows.push(item(String(a.id), a.name || a.email || a.username,
        `<span class="badge ${a.enabled ? 'imap' : 'warn'}">${a.enabled ? 'IMAP' : '停用'}</span>`));
    }
    box.innerHTML = rows.join('');
  }

  function renderInbox() {
    const list = $('#inbox-list');
    const items = state.messages;
    const empty = $('#inbox-empty');
    empty.hidden = items.length > 0;
    if (!items.length) {
      empty.textContent = state.mailbox === 'capture'
        ? `还没有捕获到邮件。到「邮箱」页查看内网捕获的接入方法，把服务的 SMTP 指向 ${captureAddress()}。`
        : '还没有邮件';
    }
    list.innerHTML = items.map((m) => {
      const sourceBadge = m.source === 'imap'
        ? '<span class="badge imap">IMAP</span>'
        : '<span class="badge smtp">内网</span>';
      const selected = state.selectedID === m.id ? ' selected' : '';
      const bottomRight = m.has_code
        ? `<div class="msg-code-line"><span class="code-chip">${esc(m.code)}</span><button type="button" class="copy-btn" data-copy-code="${esc(m.code)}" title="复制验证码" aria-label="复制验证码 ${esc(m.code)}">${COPY_ICON}</button></div>`
        : '';
      return `
        <div class="card clickable msg-item${selected}" data-msg="${m.id}">
          <div class="msg-item-top">
            <span class="msg-from-line">${esc(m.from || m.account_name || (m.source === 'imap' ? 'IMAP' : '内网捕获'))}</span>
            <span class="time">${esc(fmtTime(m.date))}</span>
          </div>
          <div class="msg-subject">${esc(m.subject || '(无主题)')}</div>
          <div class="msg-snippet">${esc(m.snippet || '')}</div>
          <div class="msg-item-bottom">
            <div class="msg-item-badges">
              ${sourceBadge}
              ${m.has_code ? `<span class="badge ${m.pushed ? 'ok' : 'warn'}">${m.pushed ? '已推送' : '未推送'}</span>` : '<span class="badge">无验证码</span>'}
            </div>
            ${bottomRight}
          </div>
        </div>`;
    }).join('');
  }

  function highlightSelected() {
    $$('#inbox-list [data-msg]').forEach((el) => {
      el.classList.toggle('selected', Number(el.dataset.msg) === state.selectedID);
    });
  }

  function readerPlaceholder() {
    const reader = $('#mail-reader');
    if (reader) {
      reader.innerHTML = '<div class="reader-empty"><div class="reader-empty-icon">✉</div><p>从左侧选择一封邮件查看内容</p></div>';
    }
  }

  async function openMessage(id) {
    try {
      const m = await api('GET', `/api/messages/${id}`);
      state.currentMessage = m;
      state.selectedID = m.id;
      highlightSelected();
      renderReader(m);
      history.replaceState(null, '', `?msg=${m.id}`);
    } catch (err) {
      toast(err.message, true);
    }
  }

  function renderReader(m) {
    const reader = $('#mail-reader');
    if (!reader) return;
    if (!m) {
      readerPlaceholder();
      return;
    }
    const codeBox = m.has_code
      ? `<div class="msg-code-box"><span class="big-code">${esc(m.code)}</span><button class="btn small" id="copy-code">复制</button></div>`
      : '';
    reader.innerHTML = `
      <div class="reader-top">
        <div>
          <div class="reader-subject">${esc(m.subject || '(无主题)')}</div>
          <div class="msg-detail-meta">
            <div>发件人：${esc(m.from || '')}</div>
            <div>收件人：${esc(m.to || '')}</div>
            <div>时间：${esc(fmtTime(m.date))} ｜ 来源：${m.source === 'imap' ? 'IMAP 邮箱' : '内网捕获'}${m.account_name ? ' ｜ 邮箱：' + esc(m.account_name) : ''}</div>
            ${m.extract_method ? `<div>抽取方式：${m.extract_method === 'ai' ? 'AI 模型' : '规则匹配'}${m.purpose ? ' ｜ 用途：' + esc(m.purpose) : ''}</div>` : ''}
          </div>
        </div>
        <button class="btn small danger" id="delete-msg">删除</button>
      </div>
      ${codeBox}
      <div class="inline-actions">
        ${m.has_code ? '<button class="btn small" id="repush">重新推送</button>' : ''}
        ${m.has_html ? '<button class="btn small" id="show-html">查看 HTML</button>' : ''}
        <button class="btn small" id="show-raw">原始邮件</button>
      </div>
      <div id="html-wrap"></div>
      <div class="section-label">正文</div>
      <pre class="msg-text">${esc(m.text_body || '(无文本内容)')}</pre>`;

    const copyBtn = $('#copy-code');
    if (copyBtn) {
      copyBtn.addEventListener('click', async () => {
        const ok = await copyText(m.code);
        if (ok) {
          toast('已复制验证码 ' + m.code);
          flashCopied(copyBtn);
        } else {
          toast('复制失败，请长按验证码手动复制', true);
        }
      });
    }
    const repushBtn = $('#repush');
    if (repushBtn) {
      repushBtn.addEventListener('click', async () => {
        repushBtn.disabled = true;
        try {
          const data = await api('POST', `/api/messages/${m.id}/repush`);
          if (data.delivered) {
            toast('已重新推送');
            loadInbox(true);
          } else {
            toast(data.message || '推送失败', true);
          }
        } catch (err) {
          toast(err.message, true);
        } finally {
          repushBtn.disabled = false;
        }
      });
    }
    const htmlBtn = $('#show-html');
    if (htmlBtn) {
      htmlBtn.addEventListener('click', () => {
        $('#html-wrap').innerHTML = `<div class="section-label">HTML 内容（远程图片已屏蔽）</div><iframe class="msg-iframe" sandbox="" src="/api/messages/${m.id}/html"></iframe>`;
        htmlBtn.disabled = true;
      });
    }
    const rawBtn = $('#show-raw');
    if (rawBtn) {
      rawBtn.addEventListener('click', () => {
        window.open(`/api/messages/${m.id}/raw`, '_blank', 'noopener');
      });
    }
    const delBtn = $('#delete-msg');
    if (delBtn) {
      delBtn.addEventListener('click', async () => {
        if (!confirm('删除这封邮件？')) return;
        delBtn.disabled = true;
        try {
          await api('DELETE', `/api/messages/${m.id}`);
          toast('已删除');
          state.currentMessage = null;
          state.selectedID = null;
          renderReader(null);
          history.replaceState(null, '', location.pathname);
          await loadInbox(true);
        } catch (err) {
          toast(err.message, true);
          delBtn.disabled = false;
        }
      });
    }
  }

  /* ---------------- accounts ---------------- */

  async function loadAccounts() {
    state.accounts = await api('GET', '/api/accounts');
    renderAccounts();
    renderSidebar();
  }

  async function loadCaptureRoute() {
    try {
      const data = await api('GET', '/api/routes/0');
      state.captureChannels = data.channel_ids || [];
    } catch {
      state.captureChannels = [];
    }
  }

  function routeChecks(accountId, selected) {
    if (!state.channels.length) {
      return '<span class="hint">还没有渠道，去「渠道」页新增</span>';
    }
    const set = new Set(selected || []);
    return state.channels.map((c) => `
      <label class="check">
        <input type="checkbox" class="route-check" data-account="${accountId}" value="${c.id}" ${set.has(c.id) ? 'checked' : ''}>
        ${esc(c.name)}
      </label>`).join('');
  }

  function captureAddress() {
    const info = state.captureInfo || {};
    let host = info.host || '';
    if (!host || host === '0.0.0.0' || host === '::') host = location.hostname || 'NAS 地址';
    return host + ':' + (info.port || '1025');
  }

  function renderAccounts() {
    const list = $('#accounts-list');
    const info = state.captureInfo || {};
    const addr = captureAddress();
    const captureDisabled = info.enabled === false;
    const capture = `
      <div class="card" data-route="0">
        <div class="card-head">
          <div>
            <div class="card-title">内网捕获 <span class="badge ok">SMTP</span></div>
            <div class="card-sub">给 NAS 上的服务当 SMTP 服务器用，不需要注册邮箱</div>
          </div>
          <div class="card-actions">
            <button class="btn small" data-copy-text="${esc(addr)}">复制 SMTP 地址</button>
          </div>
        </div>
        ${captureDisabled ? '<div class="card-error">内网捕获未启用，请在配置中打开 smtp.enabled。</div>' : `
        <div class="capture-guide">
          <div class="capture-row"><span class="capture-key">SMTP 地址</span><code>${esc(addr)}</code></div>
          <div class="capture-row"><span class="capture-key">加密 / TLS</span><span>关闭（不提供 TLS）</span></div>
          <div class="capture-row"><span class="capture-key">用户名 / 密码</span><span>随便填，或留空</span></div>
          <div class="capture-row"><span class="capture-key">发件人 / 收件人</span><span>任意地址都会被收下</span></div>
          <div class="hint capture-steps">
            用法：在 Gitea、青龙等服务的邮件设置里，把 SMTP 服务器填成上面的地址，关闭 SSL/TLS，保存后发一封测试邮件，然后到「收件箱 → 内网捕获」查看。
            这个端口不校验凭据、不加密，只给局域网内的服务用，不要映射到公网。
          </div>
        </div>`}
        <div class="card-row"><span class="label">推送到：</span>${routeChecks(0, state.captureChannels)}</div>
      </div>`;
    const cards = state.accounts.map((a) => `
      <div class="card" data-account-id="${a.id}">
        <div class="card-head">
          <div>
            <div class="card-title">${esc(a.name)} <span class="badge ${a.enabled ? 'ok' : 'warn'}">${a.enabled ? '启用' : '停用'}</span></div>
            <div class="card-sub">${esc(a.username)} @ ${esc(a.host)}:${a.port} (${esc(a.security)}) · 文件夹 ${esc(a.folder)} · 兜底 ${a.poll_interval_sec}s</div>
            <div class="card-sub">最近拉取：${a.last_poll_at ? esc(fmtTime(a.last_poll_at)) : '尚未'}</div>
            ${a.last_error ? `<div class="card-error">最近错误：${esc(a.last_error)}</div>` : ''}
          </div>
          <div class="card-actions">
            <button class="btn small" data-act="test" data-id="${a.id}">测试</button>
            <button class="btn small" data-act="edit" data-id="${a.id}">编辑</button>
            <button class="btn small danger" data-act="del" data-id="${a.id}">删除</button>
          </div>
        </div>
        <div class="card-row" data-route="${a.id}"><span class="label">推送到：</span>${routeChecks(a.id, a.channel_ids)}</div>
      </div>`).join('');
    list.innerHTML = capture + cards;
  }

  const PROVIDERS = {
    gmail: {
      label: 'Gmail / Google 账号',
      host: 'imap.gmail.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整 Gmail 地址，如 name@gmail.com',
      passwordLabel: '应用专用密码（不是 Google 登录密码）',
      help: '先给 Google 账号开启两步验证，再到「应用专用密码」页面生成 16 位密码；Gmail 设置 → 转发和 POP/IMAP 里确认已开启 IMAP。',
      link: { href: 'https://myaccount.google.com/apppasswords', text: '打开 Google 应用专用密码页面' },
    },
    qq: {
      label: 'QQ 邮箱',
      host: 'imap.qq.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整 QQ 邮箱地址，如 123456@qq.com',
      passwordLabel: '授权码（不是 QQ 登录密码）',
      help: 'QQ 邮箱网页版 → 设置 → 账户 → 开启「IMAP/SMTP 服务」，按提示发送短信后得到 16 位授权码。',
      link: { href: 'https://mail.qq.com/', text: '打开 QQ 邮箱网页版' },
    },
    '163': {
      label: '网易 163 邮箱',
      host: 'imap.163.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整 163 邮箱地址，如 name@163.com',
      passwordLabel: '授权码（不是邮箱登录密码）',
      help: '163 邮箱网页版 → 设置 → POP3/SMTP/IMAP → 开启 IMAP/SMTP 服务，新增授权密码后把它填到这里。',
      link: { href: 'https://mail.163.com/', text: '打开 163 邮箱网页版' },
    },
    '126': {
      label: '网易 126 邮箱',
      host: 'imap.126.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整 126 邮箱地址，如 name@126.com',
      passwordLabel: '授权码（不是邮箱登录密码）',
      help: '126 邮箱网页版 → 设置 → POP3/SMTP/IMAP → 开启 IMAP/SMTP 服务，新增授权密码后把它填到这里。',
      link: { href: 'https://mail.126.com/', text: '打开 126 邮箱网页版' },
    },
    icloud: {
      label: 'iCloud 邮件',
      host: 'imap.mail.me.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整 iCloud 邮箱地址，如 name@icloud.com',
      passwordLabel: 'App 专用密码（不是 Apple ID 密码）',
      help: 'Apple ID 开启两步验证后，在「登录与安全 → App 专用密码」生成一个密码填到这里。',
      link: { href: 'https://appleid.apple.com/account/manage', text: '打开 Apple ID 管理页面' },
    },
    outlook: {
      label: 'Outlook / Hotmail',
      host: 'outlook.office365.com', port: 993, security: 'tls', folder: 'INBOX',
      usernameHint: '完整邮箱地址，如 name@outlook.com',
      passwordLabel: '应用密码（失败说明该账号要求 OAuth）',
      help: '微软逐步要求 OAuth：如果应用密码测试失败，说明这个账号不能再用密码方式读取 IMAP，可以在 Outlook 里设置转发规则到其它邮箱。',
    },
    custom: {
      label: '自定义（手动填写）',
      help: '不知道服务器地址时看邮箱服务商的 IMAP 帮助文档。常见是 993 端口 + SSL/TLS，用户名一般是完整邮箱地址，密码多为「授权码 / 应用专用密码」。',
    },
  };

  function guessProvider(host) {
    const h = String(host || '').toLowerCase();
    if (h === 'imap.gmail.com') return 'gmail';
    if (h === 'imap.qq.com') return 'qq';
    if (h === 'imap.163.com') return '163';
    if (h === 'imap.126.com') return '126';
    if (h === 'imap.mail.me.com') return 'icloud';
    if (h === 'outlook.office365.com' || h === 'imap-mail.outlook.com') return 'outlook';
    return 'custom';
  }

  function openAccountModal(account) {
    state.editingAccount = account || null;
    const val = (v, fallback = '') => esc(v == null || v === '' ? fallback : v);
    const security = account ? account.security : 'tls';
    const enabled = account ? account.enabled : true;
    const port = account ? account.port : 993;
    const providerKey = account ? guessProvider(account.host) : '';
    const providerOptions = ['<option value="">选择邮箱服务商，自动填写服务器…</option>']
      .concat(Object.entries(PROVIDERS).map(([key, p]) =>
        `<option value="${key}" ${providerKey === key ? 'selected' : ''}>${esc(p.label)}</option>`))
      .join('');
    const html = `
      <form id="account-form" class="form-grid" autocomplete="off">
        <label class="field full"><span>邮箱类型</span><select id="account-provider" name="provider">${providerOptions}</select></label>
        <div class="full provider-help" id="provider-help"></div>
        <label class="field"><span>名称（显示用）</span><input name="name" value="${val(account && account.name)}"></label>
        <label class="field"><span>邮箱地址（可选）</span><input name="email" type="email" value="${val(account && account.email)}"></label>
        <label class="field"><span>IMAP 服务器</span><input name="host" required value="${val(account && account.host)}" placeholder="imap.gmail.com"></label>
        <label class="field"><span>端口</span><input name="port" type="number" min="1" max="65535" required value="${val(port)}"></label>
        <label class="field"><span>加密方式</span>
          <select name="security">
            <option value="tls" ${security === 'tls' ? 'selected' : ''}>SSL/TLS（993）</option>
            <option value="starttls" ${security === 'starttls' ? 'selected' : ''}>STARTTLS（143）</option>
            <option value="none" ${security === 'none' ? 'selected' : ''}>无加密（仅内网）</option>
          </select>
        </label>
        <label class="field"><span>文件夹</span><input name="folder" value="${val(account && account.folder, 'INBOX')}"></label>
        <label class="field full"><span>用户名</span><input name="username" required value="${val(account && account.username)}" autocomplete="username"></label>
        <label class="field full"><span id="password-label">密码 / 授权码${account ? '（留空表示不修改）' : ''}</span><input name="password" type="password" ${account ? '' : 'required'} autocomplete="new-password"></label>
        <label class="field"><span>兜底轮询间隔（秒）</span><input name="poll" type="number" min="10" value="${val(account && account.poll_interval_sec, 60)}"></label>
        <label class="field"><span>启用</span>
          <select name="enabled">
            <option value="1" ${enabled ? 'selected' : ''}>启用</option>
            <option value="0" ${enabled ? '' : 'selected'}>停用</option>
          </select>
        </label>
        <div class="full hint">支持 IMAP IDLE 的邮箱会保持长连接，新邮件几秒内处理；这个间隔只用于不支持 IDLE 的邮箱，以及长连接的兜底检查。</div>
        <div class="full inline-actions">
          <button type="submit" class="btn primary">保存</button>
          <button type="button" class="btn" id="account-test-btn">测试连接</button>
          <span id="account-test-result" class="hint"></span>
        </div>
      </form>`;
    openModal(account ? '编辑邮箱' : '新增邮箱', html);

    const form = $('#account-form');
    const providerSelect = $('#account-provider');
    const providerHelp = $('#provider-help');
    const passwordLabel = $('#password-label');
    const hostInput = form.elements.namedItem('host');
    const portInput = form.elements.namedItem('port');
    const securityInput = form.elements.namedItem('security');
    const folderInput = form.elements.namedItem('folder');
    const usernameInput = form.elements.namedItem('username');
    const passwordInput = form.elements.namedItem('password');

    const providerHints = (key) => {
      const p = PROVIDERS[key];
      const label = p && p.passwordLabel ? p.passwordLabel : '密码 / 授权码';
      passwordLabel.textContent = label + (account ? '（留空表示不修改）' : '');
      passwordInput.placeholder = p && p.passwordLabel ? p.passwordLabel : '';
      usernameInput.placeholder = p && p.usernameHint ? p.usernameHint : '';
      if (!p) {
        providerHelp.innerHTML = '<span class="hint">先选一个邮箱服务商，会自动填好 IMAP 服务器、端口、加密方式和说明；也可以选「自定义」自己填。</span>';
        return;
      }
      const link = p.link ? ` <a href="${esc(p.link.href)}" target="_blank" rel="noopener">${esc(p.link.text)}</a>` : '';
      providerHelp.innerHTML = `<strong>${esc(p.label)}</strong>：${esc(p.help)}${link}`;
    };
    const applyProvider = (key) => {
      const p = PROVIDERS[key];
      providerHints(key);
      if (p && p.host) {
        hostInput.value = p.host;
        portInput.value = String(p.port);
        securityInput.value = p.security;
        folderInput.value = p.folder;
      }
    };
    providerHints(providerKey);
    providerSelect.addEventListener('change', () => applyProvider(providerSelect.value));

    const collect = () => {
      const fd = new FormData(form);
      return {
        name: fd.get('name') || '',
        email: fd.get('email') || '',
        host: fd.get('host') || '',
        port: Number(fd.get('port')) || 0,
        security: fd.get('security') || 'tls',
        username: fd.get('username') || '',
        password: fd.get('password') || '',
        folder: fd.get('folder') || '',
        poll_interval_sec: Number(fd.get('poll')) || 0,
        enabled: fd.get('enabled') === '1',
      };
    };

    $('#account-test-btn').addEventListener('click', async () => {
      const btn = $('#account-test-btn');
      const out = $('#account-test-result');
      const payload = collect();
      btn.disabled = true;
      out.textContent = '测试中…';
      try {
        const data = account
          ? await api('POST', `/api/accounts/${account.id}/test`, payload)
          : await api('POST', '/api/accounts/test', payload);
        out.textContent = data.message || (data.ok ? '连接成功' : '连接失败');
        toast(data.message || (data.ok ? '连接成功' : '连接失败'), !data.ok);
      } catch (err) {
        out.textContent = err.message;
        toast(err.message, true);
      } finally {
        btn.disabled = false;
      }
    });

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      const payload = collect();
      payload.channel_ids = account ? (account.channel_ids || []) : [];
      const submit = form.querySelector('button[type="submit"]');
      submit.disabled = true;
      try {
        const data = account
          ? await api('PUT', `/api/accounts/${account.id}`, payload)
          : await api('POST', '/api/accounts', payload);
        toast(account ? '邮箱已保存' : '邮箱已添加，将开始拉取');
        closeModal();
        await loadAccounts();
        await loadInbox(true);
      } catch (err) {
        toast(err.message, true);
        submit.disabled = false;
      }
    });
  }

  async function handleAccountClick(e) {
    const copyBtn = e.target.closest('[data-copy-text]');
    if (copyBtn) {
      copyText(copyBtn.dataset.copyText).then((ok) => {
        if (ok) {
          toast('已复制 SMTP 地址 ' + copyBtn.dataset.copyText);
          flashCopied(copyBtn);
        } else {
          toast('复制失败，请手动复制 SMTP 地址', true);
        }
      });
      return;
    }
    const btn = e.target.closest('[data-act]');
    if (!btn) return;
    const id = Number(btn.dataset.id);
    const account = state.accounts.find((a) => a.id === id);
    if (!account) return;
    if (btn.dataset.act === 'edit') {
      openAccountModal(account);
      return;
    }
    if (btn.dataset.act === 'test') {
      btn.disabled = true;
      try {
        const data = await api('POST', `/api/accounts/${id}/test`, {});
        toast(data.message || (data.ok ? '连接成功' : '连接失败'), !data.ok);
        if (data.ok) loadAccounts();
      } catch (err) {
        toast(err.message, true);
      } finally {
        btn.disabled = false;
      }
      return;
    }
    if (btn.dataset.act === 'del') {
      if (!confirm(`删除邮箱「${account.name}」？该邮箱的历史邮件也会被删除。`)) return;
      btn.disabled = true;
      try {
        await api('DELETE', `/api/accounts/${id}`);
        toast('已删除');
        await loadAccounts();
        await loadInbox(true);
      } catch (err) {
        toast(err.message, true);
        btn.disabled = false;
      }
    }
  }

  async function handleRouteChange(e) {
    const input = e.target.closest('input.route-check');
    if (!input) return;
    const row = input.closest('[data-route]');
    if (!row) return;
    const route = row.dataset.route;
    const ids = $$('input.route-check:checked', row).map((el) => Number(el.value));
    try {
      await api('PUT', `/api/routes/${route}`, { channel_ids: ids });
      if (route === '0') {
        state.captureChannels = ids;
      } else {
        const acc = state.accounts.find((a) => String(a.id) === route);
        if (acc) acc.channel_ids = ids;
      }
      toast('路由已保存');
    } catch (err) {
      toast(err.message, true);
      await loadAccounts();
    }
  }

  /* ---------------- channels ---------------- */

  async function loadChannels() {
    state.channels = await api('GET', '/api/channels');
    renderChannels();
  }

  function mask(s) {
    s = String(s || '');
    if (s.length <= 8) return s ? s.slice(0, 2) + '***' : '';
    return s.slice(0, 4) + '…' + s.slice(-4);
  }

  function channelSummary(c) {
    const cfg = c.config || {};
    if (c.type === 'bark') {
      return `Bark · ${cfg.server_url || 'https://api.day.app'} · key ${mask(cfg.device_key)}`;
    }
    if (c.type === 'ntfy') {
      return `ntfy · ${cfg.server_url || 'https://ntfy.sh'} / ${cfg.topic || ''}`;
    }
    if (c.type === 'windows') {
      return `Windows 桌面 · ${cfg.url || ''}`;
    }
    if (c.type === 'webhook') {
      return `Webhook · ${(cfg.method || 'POST')} ${cfg.url || ''}`;
    }
    return c.type;
  }

  function renderChannels() {
    const list = $('#channels-list');
    if (!state.channels.length) {
      list.innerHTML = '<p class="empty">还没有推送渠道</p>';
      return;
    }
    list.innerHTML = state.channels.map((c) => `
      <div class="card" data-channel-id="${c.id}">
        <div class="card-head">
          <div>
            <div class="card-title">${esc(c.name)} <span class="badge">${esc(c.type)}</span> <span class="badge ${c.enabled ? 'ok' : 'warn'}">${c.enabled ? '启用' : '停用'}</span></div>
            <div class="card-sub">${esc(channelSummary(c))}</div>
          </div>
          <div class="card-actions">
            <button class="btn small" data-act="test" data-id="${c.id}">测试</button>
            <button class="btn small" data-act="edit" data-id="${c.id}">编辑</button>
            <button class="btn small danger" data-act="del" data-id="${c.id}">删除</button>
          </div>
        </div>
      </div>`).join('');
  }

  function channelFields(type, cfg = {}) {
    const v = (x, fallback = '') => esc(x == null || x === '' ? fallback : x);
    if (type === 'bark') {
      const level = cfg.level || 'timeSensitive';
      const autoCopy = cfg.auto_copy !== false;
      const action = cfg.action || 'alert';
      return `
        <div class="full provider-help">Device Key 在 Bark App 首页的「测试 URL」里：<code>https://api.day.app/&lt;key&gt;/…</code>，是那串较短的 key，不是 64 位设备令牌。如果你在 App 里改过服务器地址，上面的 Bark 服务器也要填同一个地址。<br>
        通知只显示验证码（标题）和邮件主题，点击不会跳转网页。Bark 没有「点一下通知直接写入剪贴板」的接口：默认点击弹出复制/分享，长按通知点「复制」或下拉通知，复制到的都是验证码本身。</div>
        <label class="field full"><span>Bark 服务器</span><input name="server_url" value="${v(cfg.server_url, 'https://api.day.app')}"></label>
        <label class="field full"><span>Device Key（App 测试 URL 里的 key）</span><input name="device_key" required value="${v(cfg.device_key)}"></label>
        <label class="field"><span>分组 group</span><input name="group" value="${v(cfg.group, 'mail-hub')}"></label>
        <label class="field"><span>中断级别</span>
          <select name="level">
            <option value="timeSensitive" ${level === 'timeSensitive' ? 'selected' : ''}>timeSensitive（时效性通知）</option>
            <option value="active" ${level === 'active' ? 'selected' : ''}>active（普通）</option>
            <option value="passive" ${level === 'passive' ? 'selected' : ''}>passive（静默）</option>
          </select>
        </label>
        <label class="field"><span>声音（可选）</span><input name="sound" value="${v(cfg.sound)}"></label>
        <label class="field"><span>图标 URL（可选）</span><input name="icon" value="${v(cfg.icon)}"></label>
        <label class="field"><span>点击通知时</span>
          <select name="action">
            <option value="alert" ${action === 'alert' ? 'selected' : ''}>弹出复制/分享（不跳转）</option>
            <option value="none" ${action === 'none' ? 'selected' : ''}>只打开 App（不跳转）</option>
          </select>
        </label>
        <label class="field"><span>自动复制验证码（下拉/左滑通知时生效）</span>
          <select name="auto_copy">
            <option value="1" ${autoCopy ? 'selected' : ''}>开启</option>
            <option value="0" ${autoCopy ? '' : 'selected'}>关闭</option>
          </select>
        </label>`;
    }
    if (type === 'ntfy') {
      const priority = Number(cfg.priority) || 4;
      return `
        <label class="field full"><span>ntfy 服务器</span><input name="server_url" value="${v(cfg.server_url, 'https://ntfy.sh')}"></label>
        <label class="field full"><span>Topic（必填）</span><input name="topic" required value="${v(cfg.topic)}"></label>
        <label class="field"><span>访问令牌 token（可选）</span><input name="token" type="password" value="${v(cfg.token)}" autocomplete="new-password"></label>
        <label class="field"><span>优先级 1–5</span><input name="priority" type="number" min="1" max="5" value="${priority}"></label>
        <label class="field"><span>标签 tags（逗号分隔）</span><input name="tags" value="${v(cfg.tags)}"></label>
        <label class="field"><span>点击跳转 URL（可选）</span><input name="click" value="${v(cfg.click)}"></label>`;
    }
    if (type === 'windows') {
      return `
        <div class="full provider-help">先在 Windows 电脑上运行 mail-hub 通知客户端（单个 exe），启动后窗口里会显示本机推送地址和访问令牌；把这两项填到这里，点「测试」客户端就会弹出通知。客户端与 mail-hub 需在同一局域网，Windows 防火墙第一次要允许「专用网络」。这条渠道直连客户端，不走上面的出站代理。</div>
        <label class="field full"><span>本机推送地址（必填）</span><input name="url" required value="${v(cfg.url)}" placeholder="http://192.168.1.23:18025"></label>
        <label class="field full"><span>访问令牌</span><input name="token" type="password" value="${v(cfg.token)}" autocomplete="new-password" placeholder="客户端窗口里显示的访问令牌"></label>`;
    }
    // webhook
    const headers = cfg.headers ? JSON.stringify(cfg.headers, null, 2) : '';
    const method = (cfg.method || 'POST').toUpperCase();
    return `
      <label class="field full"><span>URL（必填）</span><input name="url" required value="${v(cfg.url)}" placeholder="http://127.0.0.1:9000/hook"></label>
      <label class="field"><span>请求方法</span>
        <select name="method">
          ${['POST', 'PUT', 'PATCH'].map((m) => `<option value="${m}" ${method === m ? 'selected' : ''}>${m}</option>`).join('')}
        </select>
      </label>
      <label class="field"><span>Content-Type</span><input name="content_type" value="${v(cfg.content_type, 'application/json')}"></label>
      <label class="field full"><span>请求头（JSON，可选）</span><textarea name="headers" rows="2" placeholder='{"Authorization":"Bearer xxx"}'>${v(headers)}</textarea></label>
      <label class="field full"><span>请求体模板（可选，留空发默认 JSON）</span><textarea name="body_template" rows="4" placeholder='{"code":"{{code}}","title":"{{title}}"}'>${v(cfg.body_template)}</textarea></label>`;
  }

  function readChannelConfig(type, form) {
    const v = (name) => {
      const el = form.elements.namedItem(name);
      return el ? el.value.trim() : '';
    };
    if (type === 'bark') {
      const cfg = {
        server_url: v('server_url') || 'https://api.day.app',
        device_key: v('device_key'),
        group: v('group') || 'mail-hub',
        level: v('level') || 'timeSensitive',
        action: v('action') || 'alert',
        auto_copy: v('auto_copy') !== '0',
      };
      if (v('sound')) cfg.sound = v('sound');
      if (v('icon')) cfg.icon = v('icon');
      return cfg;
    }
    if (type === 'ntfy') {
      const cfg = {
        server_url: v('server_url') || 'https://ntfy.sh',
        topic: v('topic'),
        priority: Number(v('priority')) || 4,
      };
      if (v('token')) cfg.token = v('token');
      if (v('tags')) cfg.tags = v('tags');
      if (v('click')) cfg.click = v('click');
      return cfg;
    }
    if (type === 'windows') {
      const cfg = { url: v('url') };
      if (v('token')) cfg.token = v('token');
      return cfg;
    }
    const cfg = { url: v('url'), method: v('method') || 'POST' };
    if (v('headers')) {
      try {
        cfg.headers = JSON.parse(v('headers'));
      } catch {
        throw new Error('请求头不是合法 JSON');
      }
    }
    if (v('content_type')) cfg.content_type = v('content_type');
    if (v('body_template')) cfg.body_template = v('body_template');
    return cfg;
  }

  function openChannelModal(channel) {
    state.editingChannel = channel || null;
    const type = channel ? channel.type : 'bark';
    const html = `
      <form id="channel-form" class="form-grid" autocomplete="off">
        <label class="field"><span>名称</span><input name="name" required value="${esc(channel ? channel.name : '')}"></label>
        <label class="field"><span>类型</span>
          <select name="type" id="channel-type">
            ${[['bark', 'Bark（iOS 推送）'], ['windows', 'Windows 桌面（局域网直推）'], ['ntfy', 'ntfy'], ['webhook', '通用 Webhook']].map(([val, label]) =>
              `<option value="${val}" ${type === val ? 'selected' : ''}>${label}</option>`).join('')}
          </select>
        </label>
        <div class="full form-grid" id="channel-fields">${channelFields(type, channel ? (channel.config || {}) : {})}</div>
        <label class="field"><span>启用</span>
          <select name="enabled">
            <option value="1" ${!channel || channel.enabled ? 'selected' : ''}>启用</option>
            <option value="0" ${channel && !channel.enabled ? 'selected' : ''}>停用</option>
          </select>
        </label>
        <div class="full inline-actions">
          <button type="submit" class="btn primary">保存</button>
        </div>
      </form>`;
    openModal(channel ? '编辑渠道' : '新增渠道', html);

    const form = $('#channel-form');
    const typeSelect = $('#channel-type');
    typeSelect.addEventListener('change', () => {
      $('#channel-fields').innerHTML = channelFields(typeSelect.value, {});
    });
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      const fd = new FormData(form);
      const selectedType = fd.get('type');
      let config;
      try {
        config = readChannelConfig(selectedType, form);
      } catch (err) {
        toast(err.message, true);
        return;
      }
      const payload = {
        name: (fd.get('name') || '').trim(),
        type: selectedType,
        config,
        enabled: fd.get('enabled') === '1',
      };
      const submit = form.querySelector('button[type="submit"]');
      submit.disabled = true;
      try {
        if (channel) {
          await api('PUT', `/api/channels/${channel.id}`, payload);
        } else {
          await api('POST', '/api/channels', payload);
        }
        toast('渠道已保存');
        closeModal();
        await loadChannels();
        await loadAccounts();
      } catch (err) {
        toast(err.message, true);
        submit.disabled = false;
      }
    });
  }

  async function handleChannelClick(e) {
    const btn = e.target.closest('[data-act]');
    if (!btn) return;
    const id = Number(btn.dataset.id);
    const channel = state.channels.find((c) => c.id === id);
    if (!channel) return;
    if (btn.dataset.act === 'edit') {
      openChannelModal(channel);
      return;
    }
    if (btn.dataset.act === 'test') {
      btn.disabled = true;
      try {
        const data = await api('POST', `/api/channels/${id}/test`);
        toast(data.message || (data.ok ? '测试推送已发送' : '测试推送失败'), !data.ok);
      } catch (err) {
        toast(err.message, true);
      } finally {
        btn.disabled = false;
      }
      return;
    }
    if (btn.dataset.act === 'del') {
      if (!confirm(`删除渠道「${channel.name}」？关联的邮箱路由会一并移除。`)) return;
      btn.disabled = true;
      try {
        await api('DELETE', `/api/channels/${id}`);
        toast('已删除');
        await loadChannels();
        await loadAccounts();
      } catch (err) {
        toast(err.message, true);
        btn.disabled = false;
      }
    }
  }

  /* ---------------- wiring ---------------- */

  /* ---------------- settings ---------------- */

  function renderSettings() {
    const list = $('#settings-list');
    if (!list) return;
    const settings = state.settings || {};
    const ai = settings.ai || {};
    list.innerHTML = `
      <div class="card">
        <div class="card-head">
          <div>
            <div class="card-title">出站代理</div>
            <div class="card-sub">访问不到 Google / Gmail 等外网服务时使用，留空表示直连</div>
          </div>
        </div>
        <form id="settings-form" class="form-grid" style="margin-top:10px" autocomplete="off">
          <label class="field full"><span>代理地址</span>
            <input name="proxy_url" value="${esc(settings.proxy_url || '')}" placeholder="http://127.0.0.1:7890">
          </label>
          <div class="full hint">支持 http://、https://、socks5://。Clash / mihomo 一般填混合端口 http://127.0.0.1:7890。保存后已连接的邮箱会自动重连。</div>
          <div class="full inline-actions">
            <button type="submit" class="btn primary">保存</button>
            <button type="button" class="btn" id="proxy-test-btn">测试连接 Gmail</button>
            <span id="proxy-test-result" class="hint"></span>
          </div>
        </form>
      </div>
      <div class="card">
        <div class="card-head">
          <div>
            <div class="card-title">AI 辅助提取</div>
            <div class="card-sub">规则没命中或拿不准时，调用 OpenAI 兼容接口判断验证码</div>
          </div>
        </div>
        <form id="ai-form" class="form-grid" style="margin-top:10px" autocomplete="off">
          <label class="field"><span>启用 AI 提取</span>
            <select name="enabled">
              <option value="1" ${ai.enabled ? 'selected' : ''}>开启</option>
              <option value="0" ${ai.enabled ? '' : 'selected'}>关闭</option>
            </select>
          </label>
          <label class="field full"><span>接口地址（OpenAI 兼容）</span>
            <input name="base_url" value="${esc(ai.base_url || '')}" placeholder="http://127.0.0.1:8317/v1">
          </label>
          <div class="full hint">接口类型必须是 <strong>OpenAI 兼容</strong>的 <code>/chat/completions</code>：地址一般以 <code>/v1</code> 结尾，程序会自动请求 <code>&lt;地址&gt;/chat/completions</code>。OpenAI、DeepSeek、Ollama、LM Studio、One API 等都可以。</div>
          <label class="field"><span>模型名称</span><input name="model" value="${esc(ai.model || '')}" placeholder="例如 gpt-4o-mini / deepseek-chat"></label>
          <label class="field"><span>API Key（本地接口可留空）</span><input name="api_key" type="password" value="${esc(ai.api_key || '')}" autocomplete="new-password"></label>
          <label class="field"><span>超时（秒）</span><input name="timeout_sec" type="number" min="5" max="300" value="${Number(ai.timeout_sec) || 20}"></label>
          <label class="field"><span>最大正文字符数</span><input name="max_chars" type="number" min="500" value="${Number(ai.max_chars) || 6000}"></label>
          <div class="full hint">规则提取不需要任何配置，始终先执行；只有规则无法确定时才调用 AI。保存后立即生效，不用重启。</div>
          <div class="full inline-actions">
            <button type="submit" class="btn primary">保存 AI 设置</button>
            <span id="ai-save-result" class="hint"></span>
          </div>
        </form>
      </div>`;
    const form = $('#settings-form');
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = form.querySelector('button[type="submit"]');
      btn.disabled = true;
      try {
        state.settings = await api('PUT', '/api/settings', {
          proxy_url: form.elements.proxy_url.value.trim(),
        });
        renderSettings();
        toast('代理设置已保存，邮箱会重新连接');
      } catch (err) {
        toast(err.message, true);
        btn.disabled = false;
      }
    });
    const testBtn = $('#proxy-test-btn');
    testBtn.addEventListener('click', async () => {
      testBtn.disabled = true;
      const result = $('#proxy-test-result');
      result.textContent = '测试中…';
      try {
        const data = await api('POST', '/api/settings/test', {
          proxy_url: form.elements.proxy_url.value.trim(),
        });
        result.textContent = data.message || (data.ok ? '连接成功' : '连接失败');
        toast(data.message || (data.ok ? '连接成功' : '连接失败'), !data.ok);
      } catch (err) {
        result.textContent = err.message;
        toast(err.message, true);
      } finally {
        testBtn.disabled = false;
      }
    });
    const aiForm = $('#ai-form');
    aiForm.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = aiForm.querySelector('button[type="submit"]');
      btn.disabled = true;
      try {
        state.settings = await api('PUT', '/api/settings', {
          ai: {
            enabled: aiForm.elements.enabled.value === '1',
            base_url: aiForm.elements.base_url.value.trim(),
            api_key: aiForm.elements.api_key.value.trim(),
            model: aiForm.elements.model.value.trim(),
            timeout_sec: Number(aiForm.elements.timeout_sec.value) || 20,
            max_chars: Number(aiForm.elements.max_chars.value) || 6000,
          },
        });
        renderSettings();
        toast('AI 设置已保存，立即生效');
      } catch (err) {
        toast(err.message, true);
        btn.disabled = false;
      }
    });
  }

  function switchTab(tab) {
    state.tab = tab;
    $$('.tab').forEach((el) => el.classList.toggle('active', el.dataset.tab === tab));
    $$('.panel').forEach((el) => el.classList.toggle('active', el.id === 'tab-' + tab));
  }

  async function loadAll() {
    try {
      const results = await Promise.allSettled([
        api('GET', '/api/accounts'),
        api('GET', '/api/channels'),
        api('GET', '/api/routes/0'),
        api('GET', '/api/capture'),
        api('GET', '/api/settings'),
      ]);
      if (results[0].status === 'fulfilled') {
        state.accounts = results[0].value;
      } else {
        toast(results[0].reason.message, true);
      }
      if (results[1].status === 'fulfilled') {
        state.channels = results[1].value;
      } else {
        toast(results[1].reason.message, true);
      }
      state.captureChannels = results[2].status === 'fulfilled'
        ? (results[2].value.channel_ids || [])
        : [];
      state.captureInfo = results[3].status === 'fulfilled' ? results[3].value : null;
      state.settings = results[4].status === 'fulfilled' ? results[4].value : {};
      renderAccounts();
      renderSidebar();
      renderChannels();
      renderSettings();
    } catch (err) {
      toast(err.message, true);
    }
  }

  function bind() {
    $$('.tab').forEach((el) => el.addEventListener('click', () => {
      switchTab(el.dataset.tab);
      if (el.dataset.tab === 'inbox') loadInbox(true);
    }));

    $('#inbox-list').addEventListener('click', (e) => {
      const copyBtn = e.target.closest('[data-copy-code]');
      if (copyBtn) {
        e.stopPropagation();
        const code = copyBtn.dataset.copyCode;
        copyText(code).then((ok) => {
          if (ok) {
            toast('已复制验证码 ' + code);
            flashCopied(copyBtn);
          } else {
            toast('复制失败，请长按验证码手动复制', true);
          }
        });
        return;
      }
      const card = e.target.closest('[data-msg]');
      if (card) openMessage(Number(card.dataset.msg));
    });
    let searchTimer = null;
    $('#inbox-search').addEventListener('input', () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => loadInbox(true), 250);
    });
    $('#mail-sidebar').addEventListener('click', (e) => {
      const btn = e.target.closest('[data-mailbox]');
      if (!btn) return;
      state.mailbox = btn.dataset.mailbox;
      renderSidebar();
      loadInbox(true);
    });
    $('#inbox-refresh').addEventListener('click', () => loadInbox());

    $('#add-account').addEventListener('click', () => openAccountModal(null));
    $('#accounts-list').addEventListener('click', handleAccountClick);
    $('#accounts-list').addEventListener('change', handleRouteChange);

    $('#add-channel').addEventListener('click', () => openChannelModal(null));
    $('#channels-list').addEventListener('click', handleChannelClick);

    $('#modal-close').addEventListener('click', closeModal);
    $('#modal').addEventListener('click', (e) => {
      if (e.target === $('#modal')) closeModal();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && state.modalOpen) closeModal();
    });
  }

  async function init() {
    bind();
    try {
      const health = await api('GET', '/healthz');
      if (health.version) {
        $('#version').textContent = health.version === 'dev' ? 'dev' : 'v' + health.version;
      }
    } catch { /* version label is optional */ }
    await loadAll();
    await loadInbox();
    const msg = new URLSearchParams(location.search).get('msg');
    if (msg) openMessage(Number(msg));

    setInterval(() => {
      if (state.tab === 'inbox' && !state.modalOpen && document.visibilityState === 'visible') {
        loadInbox(true);
      }
    }, 20000);
  }

  init();
})();
