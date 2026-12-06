(() => {
  'use strict';

  const api = window.zynx;
  const $ = (id) => document.getElementById(id);

  const state = {
    ready: false,
    running: false,
    projectRoot: '',
    mode: 'build',
    sessionId: null,
    renderedSessionId: null,
    sessions: [],
    auth: null,
    currentAssistant: null,
    lastAssistant: null,
    messages: [],
    toolQueues: new Map(),
    renderRaf: null,
    thinkingEl: null,
    autoScroll: true,
    pollTimer: null,
    permissionQueue: [],
    activePermission: null,
    loginMode: 'login',
    loginPrompted: false,
  };

  const els = {};

  function cacheEls() {
    Object.assign(els, {
      app: $('app'),
      sidebar: $('sidebar'),
      toggleSidebar: $('toggle-sidebar'),
      newChat: $('new-chat'),
      refreshSessions: $('refresh-sessions'),
      sessionSearch: $('session-search'),
      sessionList: $('session-list'),
      projectChip: $('project-chip'),
      projectName: $('project-name'),
      accountRow: $('account-row'),
      accountAvatar: $('account-avatar'),
      accountName: $('account-name'),
      accountSub: $('account-sub'),
      accountDot: $('account-dot'),
      chatTitle: $('chat-title'),
      chatSubtitle: $('chat-subtitle'),
      chatScroll: $('chat-scroll'),
      welcome: $('welcome'),
      messages: $('messages'),
      composer: $('composer'),
      composerBox: $('composer-box'),
      composerStatus: $('composer-status'),
      composerDot: $('composer-dot'),
      sendBtn: $('send-btn'),
      modeSwitch: $('mode-switch'),
      openCli: $('open-cli'),
      openSettings: $('open-settings'),
      winMin: $('win-min'),
      winMax: $('win-max'),
      winClose: $('win-close'),
      maxIcon: $('max-icon'),
      permissionModal: $('permission-modal'),
      permissionDetail: $('permission-detail'),
      permissionCategory: $('permission-category'),
      permissionDeny: $('permission-deny'),
      permissionAllow: $('permission-allow'),
      permissionAlways: $('permission-always'),
      loginModal: $('login-modal'),
      loginClose: $('login-close'),
      loginTitle: $('login-title'),
      loginSub: $('login-sub'),
      loginError: $('login-error'),
      loginNameField: $('login-name-field'),
      loginName: $('login-name'),
      loginEmail: $('login-email'),
      loginPassword: $('login-password'),
      loginPasswordToggle: $('login-password-toggle'),
      loginSubmit: $('login-submit'),
      loginSwitchText: $('login-switch-text'),
      loginSwitch: $('login-switch'),
      loginUseToken: $('login-use-token'),
      settingsModal: $('settings-modal'),
      settingsClose: $('settings-close'),
      settingsAvatar: $('settings-avatar'),
      settingsAccountName: $('settings-account-name'),
      settingsAccountEmail: $('settings-account-email'),
      settingsPlanPill: $('settings-plan-pill'),
      settingsProjectPath: $('settings-project-path'),
      settingsChangeProject: $('settings-change-project'),
      settingsVersion: $('settings-version'),
      tokenInput: $('token-input'),
      saveToken: $('save-token'),
      openLogin: $('open-login'),
      logout: $('logout'),
      openWebsite: $('open-website'),
      toastStack: $('toast-stack'),
    });
  }

  function bindEvents() {
    els.winMin.addEventListener('click', () => api.windowMinimize());
    els.winMax.addEventListener('click', () => api.windowMaximize());
    els.winClose.addEventListener('click', () => api.windowClose());
    document.querySelector('.titlebar-drag').addEventListener('dblclick', () => api.windowMaximize());

    els.toggleSidebar.addEventListener('click', () => els.app.classList.toggle('sidebar-closed'));
    els.newChat.addEventListener('click', newChat);
    els.refreshSessions.addEventListener('click', () => {
      renderSessions();
      toast('Chat list refreshed.');
    });
    els.sessionSearch.addEventListener('input', renderSessions);
    els.projectChip.addEventListener('click', chooseProject);
    els.accountRow.addEventListener('click', () => {
      if (state.auth && state.auth.loggedIn) openSettings();
      else openLogin();
    });

    els.composer.addEventListener('input', () => {
      autoResize();
      updateSendButton();
    });
    els.composer.addEventListener('keydown', (event) => {
      if (event.key === 'Enter' && !event.shiftKey) {
        event.preventDefault();
        sendMessage();
      }
    });
    els.sendBtn.addEventListener('click', sendMessage);

    els.modeSwitch.addEventListener('click', (event) => {
      const button = event.target.closest('button[data-mode]');
      if (button) setMode(button.dataset.mode);
    });

    els.openCli.addEventListener('click', () => api.openCli(''));
    els.openSettings.addEventListener('click', openSettings);
    els.settingsClose.addEventListener('click', closeSettings);
    els.settingsChangeProject.addEventListener('click', async () => {
      closeSettings();
      await chooseProject();
    });
    els.saveToken.addEventListener('click', saveToken);
    els.tokenInput.addEventListener('keydown', (event) => {
      if (event.key === 'Enter') saveToken();
    });
    els.openLogin.addEventListener('click', () => {
      closeSettings();
      openLogin();
    });
    els.logout.addEventListener('click', logout);
    els.openWebsite.addEventListener('click', () => api.openExternal('https://zynx.blueflutex.in'));

    els.loginClose.addEventListener('click', closeLogin);
    els.loginSwitch.addEventListener('click', () => setLoginMode(state.loginMode === 'login' ? 'register' : 'login'));
    els.loginSubmit.addEventListener('click', submitLogin);
    els.loginUseToken.addEventListener('click', () => {
      closeLogin();
      openSettings();
      setTimeout(() => els.tokenInput.focus(), 80);
    });
    els.loginPasswordToggle.addEventListener('click', () => {
      const show = els.loginPassword.type === 'password';
      els.loginPassword.type = show ? 'text' : 'password';
      els.loginPasswordToggle.textContent = show ? 'Hide' : 'Show';
    });
    for (const input of [els.loginName, els.loginEmail, els.loginPassword]) {
      input.addEventListener('keydown', (event) => {
        if (event.key === 'Enter') {
          event.preventDefault();
          submitLogin();
        }
      });
    }
    els.loginModal.addEventListener('click', (event) => {
      if (event.target === els.loginModal) closeLogin();
    });

    els.permissionDeny.addEventListener('click', () => answerPermission('n'));
    els.permissionAllow.addEventListener('click', () => answerPermission('y'));
    els.permissionAlways.addEventListener('click', () => answerPermission('a'));

    els.settingsModal.addEventListener('click', (event) => {
      if (event.target === els.settingsModal) closeSettings();
    });

    els.chatScroll.addEventListener('scroll', () => {
      state.autoScroll = distanceFromBottom() < 140;
    });

    els.messages.addEventListener('click', async (event) => {
      const button = event.target.closest('.copy-btn');
      if (!button) return;
      const code = button.closest('.code-block')?.querySelector('code');
      if (!code) return;
      const label = button.querySelector('span');
      try {
        await copyText(code.textContent || '');
        if (label) {
          label.textContent = 'Copied';
          setTimeout(() => { label.textContent = 'Copy'; }, 1200);
        }
      } catch {}
    });

    document.querySelectorAll('.suggestion').forEach((button) => {
      button.addEventListener('click', () => {
        els.composer.value = button.dataset.prompt || '';
        autoResize();
        updateSendButton();
        els.composer.focus();
      });
    });

    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape') {
        if (!els.loginModal.classList.contains('hidden')) closeLogin();
        else if (!els.settingsModal.classList.contains('hidden')) closeSettings();
        return;
      }
      if (event.ctrlKey && !event.shiftKey && !event.altKey) {
        if (event.key.toLowerCase() === 'n') { event.preventDefault(); newChat(); }
        else if (event.key.toLowerCase() === 'k') { event.preventDefault(); els.sessionSearch.focus(); }
        else if (event.key.toLowerCase() === 'l') { event.preventDefault(); els.composer.focus(); }
      }
    });
  }

  function subscribeEvents() {
    api.on('state:update', (next) => applyState(next));
    api.on('sessions:update', (sessions) => {
      state.sessions = Array.isArray(sessions) ? sessions : [];
      renderSessions();
    });
    api.on('chat:event', onAgentEvent);
    api.on('chat:running', (running) => setRunning(!!running));
    api.on('chat:done', (payload) => {
      if (payload && payload.session) setChatTitle(payload.session.title);
    });
    api.on('chat:error', (payload) => {
      hideThinking();
      if (state.currentAssistant) endAssistant();
      addNotice('error', payload?.message || 'Something went wrong.');
      toast(payload?.message || 'Zynx hit an error.', 'error');
    });
    api.on('permission:request', onPermissionRequest);
    api.on('permission:cancel', ({ id }) => {
      if (state.activePermission && state.activePermission.id === id) {
        state.activePermission = null;
        els.permissionModal.classList.add('hidden');
        showNextPermission();
      } else {
        state.permissionQueue = state.permissionQueue.filter((item) => item.id !== id);
      }
    });
    api.on('app:log', (message) => console.log('[zynx]', message));
    api.on('app:fatal', (payload) => {
      addNotice('error', payload?.message || 'A fatal error occurred.');
      toast(payload?.message || 'A fatal error occurred.', 'error');
    });
    api.on('window:maximized', (maximized) => {
      els.maxIcon.setAttribute('href', maximized ? '#i-restore' : '#i-maximize');
    });
  }

  async function init() {
    cacheEls();
    if (!api) {
      document.body.innerHTML = '<div style="padding:40px;color:#f87171;font-family:Segoe UI">Zynx could not load its desktop bridge.</div>';
      return;
    }
    bindEvents();
    subscribeEvents();
    autoResize();
    updateSendButton();
    refreshAuth();
    els.settingsVersion.textContent = '1.0.0';
    try {
      const next = await api.getState();
      if (next && next.ready) applyState(next);
      else waitForReady();
    } catch (error) {
      toast(error.message || 'Could not read app state.', 'error');
    }
  }

  function waitForReady() {
    setStarting();
    if (state.pollTimer) return;
    let attempts = 0;
    state.pollTimer = setInterval(async () => {
      attempts++;
      try {
        const next = await api.getState();
        if (next && next.ready) {
          clearInterval(state.pollTimer);
          state.pollTimer = null;
          applyState(next);
        }
      } catch {}
      if (attempts > 120) {
        clearInterval(state.pollTimer);
        state.pollTimer = null;
        setStatus('Zynx is taking too long to start.');
      }
    }, 500);
  }

  function setStarting() {
    setStatus('Starting Zynx…');
    els.composerDot.className = 'status-dot offline';
    els.sendBtn.disabled = true;
  }

  function setStatus(text) {
    els.composerStatus.textContent = text;
  }

  function applyState(next) {
    if (!next) return;
    if (next.ready === false) {
      setStarting();
      return;
    }
    if (state.pollTimer) {
      clearInterval(state.pollTimer);
      state.pollTimer = null;
    }
    const projectChanged = next.projectRoot && state.projectRoot && next.projectRoot !== state.projectRoot;
    state.ready = true;
    state.projectRoot = next.projectRoot || state.projectRoot;
    state.mode = next.mode || state.mode;
    state.sessions = Array.isArray(next.sessions) ? next.sessions : state.sessions;
    if (next.version) els.settingsVersion.textContent = next.version;
    if (projectChanged) state.renderedSessionId = null;

    if (next.session) {
      state.sessionId = next.session.id;
      setChatTitle(next.session.title);
      if (state.renderedSessionId !== next.session.id) {
        renderHistory(next.session);
        state.renderedSessionId = next.session.id;
      }
    }

    renderSessions();
    updateProject();
    updateMode();
    updateSendButton();
    setStatus(state.running ? 'Zynx is working…' : 'Ready');
    els.composerDot.className = 'status-dot' + (state.running ? ' busy' : '');
    maybePromptLogin();
  }

  function updateProject() {
    const name = state.projectRoot
      ? state.projectRoot.split(/[\\/]/).filter(Boolean).pop()
      : 'No project';
    els.projectName.textContent = name || state.projectRoot;
    els.projectChip.title = state.projectRoot ? `Project: ${state.projectRoot}` : 'Choose a project folder';
    els.settingsProjectPath.textContent = state.projectRoot || 'No project selected';
  }

  function updateMode() {
    els.modeSwitch.querySelectorAll('button[data-mode]').forEach((button) => {
      button.classList.toggle('active', button.dataset.mode === state.mode);
    });
    els.chatSubtitle.textContent = state.mode === 'plan' ? 'Plan mode · read-only tools' : 'Zynx Router · build mode';
  }

  async function setMode(mode) {
    if (!state.ready) return;
    if (state.running) {
      toast('Stop the current response before changing modes.', 'error');
      return;
    }
    const previous = state.mode;
    state.mode = mode;
    updateMode();
    const result = await api.setMode(mode);
    if (!result || !result.ok) {
      state.mode = previous;
      updateMode();
      toast(result?.error || 'Could not change mode.', 'error');
    }
  }

  function setChatTitle(title) {
    els.chatTitle.textContent = prettyTitle(title);
  }

  function prettyTitle(title) {
    return !title || title === 'New session' ? 'New chat' : title;
  }

  function renderHistory(session) {
    els.messages.textContent = '';
    state.messages = [];
    state.currentAssistant = null;
    state.lastAssistant = null;
    state.thinkingEl = null;
    state.toolQueues.clear();
    if (state.renderRaf) {
      cancelAnimationFrame(state.renderRaf);
      state.renderRaf = null;
    }
    const history = Array.isArray(session.history) ? session.history : [];
    if (!history.length) {
      els.welcome.classList.remove('hidden');
      return;
    }
    els.welcome.classList.add('hidden');
    for (const item of history) {
      if (item.role === 'user') addUserMessage(item.content, false);
      else if (item.role === 'assistant') {
        const message = createAssistantMessage();
        message.content = item.content || '';
        message.contentEl.innerHTML = renderMarkdown(message.content);
        message.node.classList.remove('streaming');
        message.streaming = false;
        state.currentAssistant = null;
        state.lastAssistant = message;
      }
    }
    if (session.toolCount) {
      addNotice('info', `${session.toolCount} tool action${session.toolCount === 1 ? '' : 's'} in this chat. The full log is in ~/.zynx/sessions.`);
    }
    scrollToBottom(true);
  }

  function addUserMessage(text, animate = true) {
    els.welcome.classList.add('hidden');
    const node = document.createElement('div');
    node.className = 'msg user';
    if (!animate) node.style.animation = 'none';
    const main = document.createElement('div');
    main.className = 'msg-main';
    const bubble = document.createElement('div');
    bubble.className = 'user-bubble';
    bubble.textContent = text;
    main.append(bubble);
    node.append(main);
    els.messages.append(node);
    state.messages.push({ role: 'user', node });
    scrollToBottom(animate);
  }

  function createAssistantMessage() {
    const node = document.createElement('div');
    node.className = 'msg assistant streaming';
    node.innerHTML = `
      <div class="msg-avatar"></div>
      <div class="msg-main">
        <div class="msg-meta">Zynx <span>· now</span></div>
        <div class="msg-content markdown"></div>
        <div class="tool-stack"></div>
      </div>`;
    els.messages.append(node);
    const message = {
      role: 'assistant',
      node,
      contentEl: node.querySelector('.msg-content'),
      toolsEl: node.querySelector('.tool-stack'),
      content: '',
      streaming: true,
    };
    state.messages.push(message);
    state.currentAssistant = message;
    state.lastAssistant = message;
    scrollToBottom();
    return message;
  }

  function beginAssistant() {
    hideThinking();
    if (state.currentAssistant) endAssistant();
    createAssistantMessage();
  }

  function endAssistant() {
    const message = state.currentAssistant;
    if (!message) return;
    if (state.renderRaf) {
      cancelAnimationFrame(state.renderRaf);
      state.renderRaf = null;
    }
    message.contentEl.innerHTML = renderMarkdown(message.content);
    message.streaming = false;
    message.node.classList.remove('streaming');
    state.lastAssistant = message;
    state.currentAssistant = null;
  }

  function queueDelta(text) {
    if (!state.currentAssistant) createAssistantMessage();
    if (!text) return;
    state.currentAssistant.content += text;
    if (state.renderRaf) return;
    state.renderRaf = requestAnimationFrame(() => {
      state.renderRaf = null;
      const message = state.currentAssistant;
      if (!message) return;
      message.contentEl.innerHTML = renderMarkdown(message.content);
      if (state.autoScroll) scrollToBottom();
    });
  }

  function onAgentEvent(event) {
    if (!event || !event.type) return;
    switch (event.type) {
      case 'assistant_start':
        beginAssistant();
        break;
      case 'delta':
        queueDelta(event.text || '');
        break;
      case 'assistant_end':
        endAssistant();
        break;
      case 'tool_start':
        addToolCard(event.tool, event.args, 'running');
        break;
      case 'tool_result':
        updateToolCard(event.tool, event.result, event.ms);
        break;
      case 'denied':
        addToolCard(event.tool, event.args, 'denied', event.reason);
        break;
      case 'notice':
        addNotice(/cancel|stop|limit|denied|error/i.test(event.text || '') ? 'warn' : 'info', event.text);
        break;
      default:
        break;
    }
  }

  function toolIcon(tool) {
    const name = String(tool || '');
    if (/^(run_command|start_process|stop_process|list_processes|read_process_logs)$/.test(name)) return 'i-terminal';
    if (/^(write|edit|apply|create|move|rename|delete)_/.test(name)) return 'i-edit';
    if (/^git_/.test(name)) return 'i-code';
    if (name === 'delegate') return 'i-spark';
    if (/^(read|list|glob|grep|find|project|dependency)/.test(name)) return 'i-list';
    return 'i-code';
  }

  function addToolCard(tool, args, status, reason) {
    const stack = state.currentAssistant?.toolsEl || state.lastAssistant?.toolsEl || els.messages;
    const card = document.createElement('details');
    card.className = 'tool-card ' + status;
    card.open = status === 'running';
    card.innerHTML = `
      <summary>
        <span class="tool-icon"><svg class="icon"><use href="#i-code"></use></svg></span>
        <span class="tool-name"></span>
        <code class="tool-args"></code>
        <span class="tool-state"></span>
      </summary>
      <div class="tool-body"><pre></pre></div>`;
    card.querySelector('.tool-icon use').setAttribute('href', '#' + toolIcon(tool));
    card.querySelector('.tool-name').textContent = tool || 'tool';
    card.querySelector('.tool-args').textContent = args || '';
    const stateEl = card.querySelector('.tool-state');
    if (status === 'running') {
      stateEl.innerHTML = '<span class="spinner"></span> Running';
    } else if (status === 'denied') {
      stateEl.textContent = 'Denied';
      const reasonEl = document.createElement('div');
      reasonEl.className = 'tool-reason';
      reasonEl.textContent = reason || 'The action was denied.';
      const body = card.querySelector('.tool-body');
      if (body) body.remove();
      card.append(reasonEl);
      card.open = true;
    }
    stack.append(card);
    const item = {
      card,
      body: card.querySelector('pre'),
      stateEl,
      tool,
      status,
    };
    if (status === 'running') {
      if (!state.toolQueues.has(tool)) state.toolQueues.set(tool, []);
      state.toolQueues.get(tool).push(item);
    }
    scrollToBottom();
    return item;
  }

  function updateToolCard(tool, result, ms) {
    const queue = state.toolQueues.get(tool);
    const item = queue && queue.shift();
    if (!item) {
      const created = addToolCard(tool, '', 'done');
      finishToolCard(created, result, ms);
      return;
    }
    finishToolCard(item, result, ms);
  }

  function finishToolCard(item, result, ms) {
    item.card.classList.remove('running');
    item.card.classList.add('done');
    item.stateEl.textContent = ms ? (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`) : 'Done';
    const text = String(result == null ? '' : result);
    item.body.textContent = text;
    item.card.open = text.length < 500;
    scrollToBottom();
  }

  function showThinking() {
    if (state.thinkingEl) return;
    const node = document.createElement('div');
    node.className = 'msg assistant';
    node.innerHTML = `
      <div class="msg-avatar"></div>
      <div class="msg-main">
        <div class="msg-meta">Zynx <span>· thinking</span></div>
        <div class="thinking"><span></span><span></span><span></span></div>
      </div>`;
    els.messages.append(node);
    state.thinkingEl = node;
    scrollToBottom();
  }

  function hideThinking() {
    if (state.thinkingEl) {
      state.thinkingEl.remove();
      state.thinkingEl = null;
    }
  }

  function addNotice(kind, text) {
    const node = document.createElement('div');
    node.className = 'notice ' + (kind === 'error' ? 'error' : kind === 'warn' ? 'warn' : '');
    node.innerHTML = `<svg class="icon"><use href="#i-${kind === 'error' || kind === 'warn' ? 'alert' : 'spark'}"></use></svg><span></span>`;
    node.querySelector('span').textContent = text || '';
    els.messages.append(node);
    scrollToBottom();
  }

  async function sendMessage() {
    if (!state.ready) return;
    if (state.running) {
      api.cancel();
      return;
    }
    const text = els.composer.value.trim();
    if (!text) return;
    addUserMessage(text);
    els.composer.value = '';
    autoResize();
    updateSendButton();
    showThinking();
    setRunning(true);
    try {
      const result = await api.sendMessage(text);
      if (!result || !result.ok) {
        hideThinking();
        setRunning(false);
        addNotice('error', result?.error || 'The message could not be sent.');
      }
    } catch (error) {
      hideThinking();
      setRunning(false);
      addNotice('error', error.message || String(error));
    }
  }

  function setRunning(running) {
    state.running = running;
    if (!running && state.currentAssistant) endAssistant();
    els.sendBtn.classList.toggle('stop', running);
    els.sendBtn.setAttribute('aria-label', running ? 'Stop' : 'Send message');
    els.sendBtn.disabled = running ? false : (!state.ready || !els.composer.value.trim());
    els.composerStatus.textContent = running ? 'Zynx is working…' : (state.ready ? 'Ready' : 'Starting Zynx…');
    els.composerDot.className = 'status-dot' + (running ? ' busy' : (state.ready ? '' : ' offline'));
    if (!running) hideThinking();
  }

  function updateSendButton() {
    if (state.running) {
      els.sendBtn.disabled = false;
      return;
    }
    els.sendBtn.disabled = !state.ready || !els.composer.value.trim();
  }

  function autoResize() {
    els.composer.style.height = 'auto';
    els.composer.style.height = Math.min(els.composer.scrollHeight, 180) + 'px';
  }

  function distanceFromBottom() {
    const el = els.chatScroll;
    return el.scrollHeight - el.scrollTop - el.clientHeight;
  }

  function scrollToBottom(force = false) {
    if (!force && !state.autoScroll) return;
    state.autoScroll = true;
    requestAnimationFrame(() => {
      els.chatScroll.scrollTop = els.chatScroll.scrollHeight;
    });
  }

  async function newChat() {
    if (!state.ready) return;
    if (state.running) {
      toast('Stop the current response first.', 'error');
      return;
    }
    const result = await api.newSession();
    if (result && result.ok) {
      state.renderedSessionId = null;
      applyState(result.state);
      els.composer.focus();
    } else {
      toast(result?.error || 'Could not start a new chat.', 'error');
    }
  }

  async function switchSession(id) {
    if (!state.ready) return;
    if (state.running) {
      toast('Stop the current response before switching chats.', 'error');
      return;
    }
    const result = await api.loadSession(id);
    if (result && result.ok) {
      state.renderedSessionId = null;
      applyState(result.state);
    } else {
      toast(result?.error || 'Could not open that chat.', 'error');
    }
  }

  async function deleteSession(id) {
    if (!window.confirm('Delete this chat? This cannot be undone.')) return;
    const result = await api.deleteSession(id);
    if (result && result.ok) {
      state.renderedSessionId = null;
      applyState(result.state);
      toast('Chat deleted.');
    } else {
      toast(result?.error || 'Could not delete the chat.', 'error');
    }
  }

  function renderSessions() {
    const query = (els.sessionSearch.value || '').trim().toLowerCase();
    const sessions = state.sessions.filter((session) => {
      if (!query) return true;
      return String(session.title || 'New chat').toLowerCase().includes(query);
    });
    els.sessionList.textContent = '';
    if (!sessions.length) {
      const empty = document.createElement('div');
      empty.className = 'session-empty';
      empty.textContent = query ? 'No chats match that search.' : 'No chats yet. Start one and it will appear here.';
      els.sessionList.append(empty);
      return;
    }
    for (const session of sessions) {
      const item = document.createElement('div');
      item.className = 'session-item' + (session.id === state.sessionId ? ' active' : '');
      item.tabIndex = 0;
      item.dataset.id = session.id;
      const title = document.createElement('span');
      title.className = 'session-title';
      title.textContent = prettyTitle(session.title);
      const meta = document.createElement('span');
      meta.className = 'session-meta';
      meta.textContent = relativeTime(session.updatedAt);
      const del = document.createElement('button');
      del.className = 'session-del';
      del.title = 'Delete chat';
      del.innerHTML = '<svg class="icon"><use href="#i-trash"></use></svg>';
      del.addEventListener('click', (event) => {
        event.stopPropagation();
        deleteSession(session.id);
      });
      item.append(title, meta, del);
      item.addEventListener('click', () => switchSession(session.id));
      item.addEventListener('keydown', (event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          switchSession(session.id);
        }
      });
      els.sessionList.append(item);
    }
  }

  function relativeTime(value) {
    const time = new Date(value).getTime();
    if (!Number.isFinite(time)) return '';
    const seconds = Math.max(0, Math.floor((Date.now() - time) / 1000));
    if (seconds < 60) return 'now';
    if (seconds < 3600) return Math.floor(seconds / 60) + 'm';
    if (seconds < 86400) return Math.floor(seconds / 3600) + 'h';
    if (seconds < 604800) return Math.floor(seconds / 86400) + 'd';
    return new Date(time).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  }

  async function chooseProject() {
    if (state.running) {
      toast('Stop the current response before changing projects.', 'error');
      return;
    }
    const result = await api.chooseProject();
    if (result && result.ok) {
      state.renderedSessionId = null;
      applyState(result.state);
      toast('Project changed.');
    } else if (result && !result.canceled) {
      toast(result.error || 'Could not open that folder.', 'error');
    }
  }

  async function refreshAuth() {
    try {
      const auth = await api.authStatus();
      state.auth = auth;
      if (auth && auth.loggedIn) {
        const name = auth.user?.name || 'Zynx user';
        const email = auth.user?.email || '';
        els.accountName.textContent = name;
        els.accountSub.textContent = email || 'Signed in';
        els.accountAvatar.textContent = initials(name);
        els.accountDot.className = 'status-dot';
        els.settingsAccountName.textContent = name;
        els.settingsAccountEmail.textContent = email;
        els.settingsAvatar.textContent = initials(name);
        els.settingsPlanPill.textContent = auth.usage ? 'Free plan' : 'Zynx';
      } else {
        els.accountName.textContent = 'Not signed in';
        els.accountSub.textContent = auth?.error ? 'Account unavailable' : 'Add a token in Settings';
        els.accountAvatar.textContent = '?';
        els.accountDot.className = 'status-dot offline';
        els.settingsAccountName.textContent = 'Not signed in';
        els.settingsAccountEmail.textContent = auth?.error || '';
        els.settingsAvatar.textContent = '?';
        els.settingsPlanPill.textContent = 'Offline';
      }
      if (!auth.loggedIn && state.ready && !state.loginPrompted) {
        state.loginPrompted = true;
        setTimeout(() => openLogin(), 450);
      }
    } catch (error) {
      els.accountSub.textContent = 'Account check failed';
      els.accountDot.className = 'status-dot offline';
    }
  }

  function maybePromptLogin() {
    if (state.ready && state.auth && !state.auth.loggedIn && !state.loginPrompted) {
      state.loginPrompted = true;
      setTimeout(() => openLogin(), 450);
    }
  }

  function initials(name) {
    return String(name || 'Z').split(/\s+/).filter(Boolean).slice(0, 2).map((part) => part[0]).join('').toUpperCase() || 'Z';
  }

  function openLogin(mode = 'login') {
    setLoginMode(mode);
    els.loginError.classList.add('hidden');
    els.loginError.textContent = '';
    if (state.auth?.user?.email && !els.loginEmail.value) els.loginEmail.value = state.auth.user.email;
    els.loginModal.classList.remove('hidden');
    setTimeout(() => {
      (mode === 'register' ? els.loginName : els.loginEmail).focus();
    }, 80);
  }

  function closeLogin() {
    els.loginModal.classList.add('hidden');
    els.loginPassword.value = '';
    els.loginPassword.type = 'password';
    els.loginPasswordToggle.textContent = 'Show';
    els.loginError.classList.add('hidden');
    state.loginPrompted = true;
  }

  function setLoginMode(mode) {
    state.loginMode = mode === 'register' ? 'register' : 'login';
    const registering = state.loginMode === 'register';
    els.loginTitle.textContent = registering ? 'Create your Zynx account' : 'Sign in to Zynx';
    els.loginSub.textContent = registering
      ? 'One account for the website, the CLI and Zynx Desktop.'
      : 'Use the same email and password as zynx.blueflutex.in.';
    els.loginSubmit.textContent = registering ? 'Create account' : 'Sign in';
    els.loginNameField.classList.toggle('hidden', !registering);
    els.loginSwitchText.textContent = registering ? 'Already have an account?' : 'New to Zynx?';
    els.loginSwitch.textContent = registering ? 'Sign in' : 'Create an account';
    els.loginPassword.autocomplete = registering ? 'new-password' : 'current-password';
  }

  function showLoginError(message) {
    els.loginError.textContent = message || 'Sign in failed.';
    els.loginError.classList.remove('hidden');
  }

  async function submitLogin() {
    if (els.loginSubmit.disabled) return;
    els.loginError.classList.add('hidden');
    const email = els.loginEmail.value.trim();
    const password = els.loginPassword.value;
    const name = els.loginName.value.trim();
    if (!email) return showLoginError('Enter your email address.');
    if (!password) return showLoginError('Enter your password.');
    if (state.loginMode === 'register' && !name) return showLoginError('Enter your name.');
    els.loginSubmit.disabled = true;
    els.loginSubmit.textContent = state.loginMode === 'register' ? 'Creating account…' : 'Signing in…';
    try {
      const result = state.loginMode === 'register'
        ? await api.register(name, email, password)
        : await api.login(email, password);
      if (!result || !result.ok) {
        showLoginError(result?.error || 'Sign in failed.');
        return;
      }
      closeLogin();
      els.loginPassword.value = '';
      await refreshAuth();
      toast(state.loginMode === 'register' ? 'Account created. Welcome to Zynx.' : 'Signed in to Zynx.');
    } catch (error) {
      showLoginError(error.message || String(error));
    } finally {
      els.loginSubmit.disabled = false;
      els.loginSubmit.textContent = state.loginMode === 'register' ? 'Create account' : 'Sign in';
    }
  }

  async function saveToken() {
    const token = els.tokenInput.value.trim();
    if (!token) {
      toast('Paste an API token first.', 'error');
      return;
    }
    els.saveToken.disabled = true;
    try {
      const result = await api.saveToken(token);
      if (result && result.ok) {
        els.tokenInput.value = '';
        toast('Token saved. Zynx is connected.');
        await refreshAuth();
      } else {
        toast(result?.error || 'The token could not be verified.', 'error');
      }
    } finally {
      els.saveToken.disabled = false;
    }
  }

  async function logout() {
    await api.logout();
    closeSettings();
    state.loginPrompted = true;
    await refreshAuth();
    openLogin();
    toast('Signed out.');
  }

  function openSettings() {
    els.settingsModal.classList.remove('hidden');
    updateProject();
    refreshAuth();
  }

  function closeSettings() {
    els.settingsModal.classList.add('hidden');
    els.tokenInput.value = '';
  }

  function onPermissionRequest(request) {
    state.permissionQueue.push(request);
    if (!state.activePermission) showNextPermission();
  }

  function showNextPermission() {
    const request = state.permissionQueue.shift();
    if (!request) {
      state.activePermission = null;
      els.permissionModal.classList.add('hidden');
      return;
    }
    state.activePermission = request;
    els.permissionCategory.textContent = request.category || 'action';
    els.permissionDetail.textContent = request.detail || 'Zynx wants to perform an action outside the chat.';
    els.permissionModal.classList.remove('hidden');
    els.permissionAllow.focus();
  }

  function answerPermission(answer) {
    const request = state.activePermission;
    if (!request) return;
    state.activePermission = null;
    els.permissionModal.classList.add('hidden');
    api.respondPermission(request.id, answer);
    setTimeout(showNextPermission, 90);
  }

  function toast(message, kind = 'info', timeout = 3600) {
    const node = document.createElement('div');
    node.className = 'toast ' + (kind === 'error' ? 'error' : '');
    node.innerHTML = `<svg class="icon"><use href="#i-${kind === 'error' ? 'alert' : 'check'}"></use></svg><span></span>`;
    node.querySelector('span').textContent = message;
    els.toastStack.append(node);
    setTimeout(() => node.remove(), timeout);
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {}
    const area = document.createElement('textarea');
    area.value = text;
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.append(area);
    area.select();
    document.execCommand('copy');
    area.remove();
  }

  /* ----------------------------- markdown ----------------------------- */

  function escapeHtml(value) {
    return String(value).replace(/[&<>"']/g, (char) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[char]));
  }

  function renderMarkdown(markdown) {
    const text = String(markdown || '').replace(/\r\n?/g, '\n');
    const parts = text.split(/```/);
    let html = '';
    for (let index = 0; index < parts.length; index++) {
      if (index % 2 === 1) {
        let code = parts[index];
        let language = '';
        const newline = code.indexOf('\n');
        if (newline !== -1) {
          const first = code.slice(0, newline).trim();
          if (/^[a-zA-Z0-9_+.#-]+$/.test(first)) {
            language = first;
            code = code.slice(newline + 1);
          }
        }
        html += codeBlock(language, code.replace(/\n$/, ''));
      } else {
        html += renderTextBlocks(parts[index]);
      }
    }
    return html;
  }

  function codeBlock(language, code) {
    return `<div class="code-block">
      <div class="code-head"><span>${escapeHtml(language || 'code')}</span><button class="copy-btn" type="button"><svg class="icon"><use href="#i-copy"></use></svg><span>Copy</span></button></div>
      <pre><code>${escapeHtml(code)}</code></pre>
    </div>`;
  }

  function isBlockStart(line) {
    return /^\s*(#{1,6})\s+/.test(line)
      || /^\s*([-*_])\1{2,}\s*$/.test(line)
      || /^\s*>\s?/.test(line)
      || /^\s*[-*+]\s+/.test(line)
      || /^\s*\d+[.)]\s+/.test(line);
  }

  function renderTextBlocks(text) {
    const lines = text.split('\n');
    let html = '';
    let index = 0;
    while (index < lines.length) {
      const line = lines[index];
      if (!line.trim()) { index++; continue; }

      let match = line.match(/^(#{1,6})\s+(.*)$/);
      if (match) {
        const level = Math.min(match[1].length, 4);
        html += `<h${level}>${inline(match[2])}</h${level}>`;
        index++;
        continue;
      }

      if (/^\s*([-*_])\1{2,}\s*$/.test(line)) {
        html += '<hr>';
        index++;
        continue;
      }

      if (/^\s*>\s?/.test(line)) {
        const buffer = [];
        while (index < lines.length && /^\s*>\s?/.test(lines[index])) {
          buffer.push(lines[index].replace(/^\s*>\s?/, ''));
          index++;
        }
        html += `<blockquote>${renderTextBlocks(buffer.join('\n'))}</blockquote>`;
        continue;
      }

      if (/^\s*[-*+]\s+/.test(line)) {
        const items = [];
        while (index < lines.length && /^\s*[-*+]\s+/.test(lines[index])) {
          items.push(`<li>${inline(lines[index].replace(/^\s*[-*+]\s+/, ''))}</li>`);
          index++;
        }
        html += `<ul>${items.join('')}</ul>`;
        continue;
      }

      if (/^\s*\d+[.)]\s+/.test(line)) {
        const items = [];
        while (index < lines.length && /^\s*\d+[.)]\s+/.test(lines[index])) {
          items.push(`<li>${inline(lines[index].replace(/^\s*\d+[.)]\s+/, ''))}</li>`);
          index++;
        }
        html += `<ol>${items.join('')}</ol>`;
        continue;
      }

      if (line.includes('|') && lines[index + 1] && /^\s*\|?\s*:?-{2,}/.test(lines[index + 1])) {
        const header = splitRow(line);
        index += 2;
        const rows = [];
        while (index < lines.length && lines[index].includes('|') && lines[index].trim()) {
          rows.push(splitRow(lines[index]));
          index++;
        }
        html += `<table><thead><tr>${header.map((cell) => `<th>${inline(cell)}</th>`).join('')}</tr></thead><tbody>${rows.map((row) => `<tr>${row.map((cell) => `<td>${inline(cell)}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
        continue;
      }

      const paragraph = [line];
      index++;
      while (index < lines.length && lines[index].trim() && !isBlockStart(lines[index])) {
        paragraph.push(lines[index]);
        index++;
      }
      html += `<p>${paragraph.map(inline).join('<br>')}</p>`;
    }
    return html;
  }

  function splitRow(line) {
    return line.replace(/^\s*\|/, '').replace(/\|\s*$/, '').split('|').map((cell) => cell.trim());
  }

  function inline(value) {
    const codes = [];
    let out = escapeHtml(value).replace(/`([^`\n]+)`/g, (_, code) => {
      codes.push(code);
      return `\u0001${codes.length - 1}\u0001`;
    });
    out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    out = out.replace(/~~([^~]+)~~/g, '<del>$1</del>');
    out = out.replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>');
    out = out.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noreferrer">$1</a>');
    out = out.replace(/\u0001(\d+)\u0001/g, (_, index) => `<code>${codes[Number(index)]}</code>`);
    return out;
  }

  document.addEventListener('DOMContentLoaded', init);
})();
