(() => {
  const invoke = (cmd) => {
    if (!window.__TAURI__ || !window.__TAURI__.core) {
      return Promise.resolve(null);
    }
    return window.__TAURI__.core.invoke(cmd);
  };

  const spinnerView = document.getElementById('spinner-view');
  const errorBox = document.getElementById('error-box');
  const errorActions = document.getElementById('error-actions');
  const errorMsg = document.getElementById('error-msg');
  const logPath = document.getElementById('log-path');
  const logTail = document.getElementById('log-tail');
  const retry = document.getElementById('retry');
  const quit = document.getElementById('quit');

  let timer = null;

  const poll = async () => {
    try {
      const state = await invoke('get_engine_status');
      if (state && state.status === 'failed') {
        spinnerView.hidden = true;
        errorBox.hidden = false;
        errorActions.hidden = false;
        errorMsg.textContent = state.message || 'The engine did not start.';
        logPath.textContent = state.log_path
          ? 'Full log: ' + state.log_path
          : '';
        logTail.textContent = state.log_tail || '';
        logTail.hidden = !state.log_tail;
      } else if (state && state.status === 'starting') {
        spinnerView.hidden = false;
        errorBox.hidden = true;
        errorActions.hidden = true;
      }
    } catch (_) {
      // Keep polling: during shell startup the command bridge may not be ready yet.
    }
    timer = window.setTimeout(poll, 1000);
  };

  retry.addEventListener('click', async () => {
    retry.disabled = true;
    try {
      await invoke('restart_engine');
      spinnerView.hidden = false;
      errorBox.hidden = true;
      errorActions.hidden = true;
    } finally {
      window.setTimeout(() => {
        retry.disabled = false;
      }, 1500);
    }
  });

  quit.addEventListener('click', () => {
    invoke('quit_engine');
  });

  window.addEventListener('beforeunload', () => {
    if (timer !== null) {
      window.clearTimeout(timer);
    }
  });

  void poll();
})();
