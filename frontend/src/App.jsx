import { useEffect, useState } from 'react';
import { useAuth } from './hooks/useAuth.js';
import { Sidebar } from './components/Sidebar.jsx';
import { Icon } from './components/Icons.jsx';
import { Login } from './pages/Login.jsx';
import { Dashboard } from './pages/Dashboard.jsx';
import { Chat } from './pages/Chat.jsx';
import { Accounts } from './pages/Accounts.jsx';
import { Models } from './pages/Models.jsx';
import { Events } from './pages/Events.jsx';
import { Logs } from './pages/Logs.jsx';
import { ApiKeys } from './pages/ApiKeys.jsx';
import { Settings } from './pages/Settings.jsx';

const THEME_KEY = 'kiro_theme';
const VALID_MODES = ['light', 'dark', 'system'];

function readThemeMode() {
  try {
    const saved = localStorage.getItem(THEME_KEY);
    return VALID_MODES.includes(saved) ? saved : 'system';
  } catch {
    return 'system';
  }
}

export default function App() {
  const { apiKey, isAuthenticated, login, logout } = useAuth();
  const [page, setPage] = useState('dashboard');
  const [themeMode, setThemeMode] = useState(readThemeMode);
  const [systemDark, setSystemDark] = useState(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return false;
    return window.matchMedia('(prefers-color-scheme: dark)').matches;
  });

  const theme = themeMode === 'system' ? (systemDark ? 'dark' : 'light') : themeMode;

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return undefined;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const update = (e) => setSystemDark(e.matches);
    setSystemDark(mq.matches);
    if (mq.addEventListener) mq.addEventListener('change', update);
    else mq.addListener(update);
    return () => {
      if (mq.removeEventListener) mq.removeEventListener('change', update);
      else mq.removeListener(update);
    };
  }, []);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
  }, [theme]);

  useEffect(() => {
    try {
      localStorage.setItem(THEME_KEY, themeMode);
    } catch {
      /* ignore */
    }
  }, [themeMode]);

  function toggleTheme() {
    setThemeMode(theme === 'dark' ? 'light' : 'dark');
  }

  function handleLogin(key) {
    login(key);
    setPage('dashboard');
  }

  if (!isAuthenticated) {
    return <Login onLogin={handleLogin} theme={theme} onThemeToggle={toggleTheme} />;
  }

  const pages = {
    dashboard: <Dashboard apiKey={apiKey} onNavigate={setPage} />,
    events: <Events apiKey={apiKey} />,
    logs: <Logs apiKey={apiKey} />,
    chat: <Chat apiKey={apiKey} />,
    accounts: <Accounts apiKey={apiKey} />,
    models: <Models apiKey={apiKey} />,
    apikeys: <ApiKeys apiKey={apiKey} />,
    settings: (
      <Settings
        apiKey={apiKey}
        onLogout={logout}
        themeMode={themeMode}
        theme={theme}
        onThemeModeChange={setThemeMode}
      />
    ),
  };

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main-content">
        跳到主要内容
      </a>

      <Sidebar
        currentPage={page}
        onNavigate={setPage}
        theme={theme}
        onThemeToggle={toggleTheme}
      />

      <div style={{ minWidth: 0 }}>
        <div className="mobile-topbar">
          <div className="brand">
            <span className="brand-mark" aria-hidden="true">
              R
            </span>
            <div className="brand-text">
              <div className="brand-name">Renter Kiro Proxy</div>
            </div>
          </div>
          <button
            type="button"
            className="btn btn-ghost btn-icon"
            onClick={toggleTheme}
            aria-label={theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'}
          >
            <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={18} />
          </button>
        </div>

        <main className="main" id="main-content" tabIndex={-1}>
          <div className="page page-enter" key={page}>
            {pages[page] || pages.dashboard}
          </div>
        </main>
      </div>
    </div>
  );
}
