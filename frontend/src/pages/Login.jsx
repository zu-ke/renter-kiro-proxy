import { useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest } from '../lib/api.js';

export function Login({ onLogin, theme, onThemeToggle }) {
  const [key, setKey] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const dark = theme === 'dark';

  async function handleSubmit(e) {
    e.preventDefault();
    const trimmed = key.trim();
    if (!trimmed || loading) return;

    setLoading(true);
    setError('');
    try {
      await apiRequest('/api/stats', { apiKey: trimmed });
      onLogin(trimmed);
    } catch (err) {
      if (err.status === 401 || err.status === 403) {
        setError('密钥不正确。请检查 PROXY_API_KEY 是否与后端环境变量一致，并确认没有多余空格。');
      } else if (err.status === 0) {
        setError('无法连接到代理服务。请确认后端已启动，并且页面与接口使用同一地址。');
      } else if (err.status >= 500) {
        setError(`服务器暂时不可用（HTTP ${err.status}）。请查看后端日志，确认服务正常后重试。`);
      } else {
        setError(`验证失败：${err.message} 请确认该密钥拥有管理权限。`);
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="auth-screen">
      <button
        type="button"
        className="btn btn-ghost btn-icon auth-theme"
        onClick={onThemeToggle}
        aria-label={dark ? '切换到浅色模式' : '切换到深色模式'}
      >
        <Icon name={dark ? 'sun' : 'moon'} size={18} />
      </button>

      <main className="auth-card anim-enter" aria-labelledby="login-title">
        <div>
          <div className="auth-brand">
            <span className="brand-mark" aria-hidden="true">
              R
            </span>
            <div>
              <div className="brand-name">Renter Kiro Proxy</div>
              <div className="brand-sub">管理面板</div>
            </div>
          </div>
          <h1 className="auth-title" id="login-title" style={{ marginTop: 18 }}>
            登录管理面板
          </h1>
          <p className="auth-sub">输入后端配置的 PROXY_API_KEY，验证通过后进入控制台。</p>
        </div>

        <form className="auth-form" onSubmit={handleSubmit}>
          <div className="field">
            <label className="field-label" htmlFor="login-key">
              PROXY_API_KEY
            </label>
            <div className="input-with-action">
              <input
                id="login-key"
                className="input font-mono"
                type={showKey ? 'text' : 'password'}
                value={key}
                onChange={(e) => setKey(e.target.value)}
                placeholder="输入代理 API 密钥"
                autoComplete="current-password"
                autoFocus
                aria-invalid={error ? 'true' : undefined}
                aria-describedby={error ? 'login-error login-hint' : 'login-hint'}
              />
              <button
                type="button"
                className="btn btn-secondary btn-icon"
                onClick={() => setShowKey((v) => !v)}
                aria-label={showKey ? '隐藏密钥' : '显示密钥'}
              >
                <Icon name={showKey ? 'eyeOff' : 'eye'} size={16} />
              </button>
            </div>
          </div>

          {error ? (
            <div className="result-strip result-strip-err" id="login-error" role="alert">
              <Icon name="alert" size={15} />
              <span>{error}</span>
            </div>
          ) : null}

          <button
            type="submit"
            className="btn btn-primary"
            disabled={loading || !key.trim()}
            aria-busy={loading}
          >
            {loading ? <span className="spinner" /> : null}
            {loading ? '正在验证…' : '登录'}
          </button>

          <p className="auth-hint" id="login-hint">
            密钥仅保存在本机浏览器（localStorage），用于访问同源管理接口，不会上传到第三方。
          </p>
        </form>
      </main>
    </div>
  );
}
