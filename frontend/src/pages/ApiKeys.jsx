import { useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest, errorMessage } from '../lib/api.js';
import { copyText } from '../lib/clipboard.js';

function maskKey(key) {
  if (!key) return '—';
  if (key.length <= 14) return `${key.slice(0, 4)}••••`;
  return `${key.slice(0, 7)}••••••••••••${key.slice(-4)}`;
}

function formatTime(value) {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

export function ApiKeys({ apiKey }) {
  const [keys, setKeys] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [customKey, setCustomKey] = useState('');
  const [formError, setFormError] = useState('');
  const [busy, setBusy] = useState(false);
  const [revealed, setRevealed] = useState({});
  const [copiedId, setCopiedId] = useState(null);
  const [confirmId, setConfirmId] = useState(null);
  const timerRef = useRef(null);

  const load = useCallback(async () => {
    if (!apiKey) return;
    setLoading(true);
    try {
      const data = await apiRequest('/api/keys', { apiKey });
      setKeys(Array.isArray(data?.keys) ? data.keys : []);
      setError('');
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setLoading(false);
    }
  }, [apiKey]);

  useEffect(() => {
    load();
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [load]);

  async function handleCreate() {
    const name = newName.trim();
    const custom = customKey.trim();
    if (!name) {
      setFormError('请先给密钥起一个名字，例如「Claude Code 本地开发」。');
      return;
    }
    if (custom) {
      if (custom.length < 16 || custom.length > 128) {
        setFormError('自定义密钥长度需在 16–128 个字符之间。');
        return;
      }
      if (/\s/.test(custom)) {
        setFormError('自定义密钥不能包含空格或换行。');
        return;
      }
    }

    setBusy(true);
    setFormError('');
    try {
      const result = await apiRequest('/api/keys', {
        apiKey,
        method: 'POST',
        body: custom ? { name, key: custom } : { name },
      });
      if (result && result.success === false) {
        setFormError(result.error || '创建失败。');
        return;
      }
      await load();
      if (result?.key?.id) {
        setRevealed((prev) => ({ ...prev, [result.key.id]: true }));
      }
      setNotice('密钥已创建。复制后填入客户端；删除后立即失效。');
      setNewName('');
      setCustomKey('');
      setCreating(false);
    } catch (e) {
      setFormError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function handleDelete(id) {
    setBusy(true);
    try {
      await apiRequest(`/api/keys/${encodeURIComponent(id)}`, {
        apiKey,
        method: 'DELETE',
      });
      setKeys((prev) => prev.filter((k) => k.id !== id));
      setConfirmId(null);
      setNotice('密钥已删除，使用该密钥的客户端会立即收到 401。');
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function handleCopy(entry) {
    const ok = await copyText(entry.key);
    if (!ok) {
      setNotice('复制失败。请点击「显示」后手动选中密钥再复制。');
      return;
    }
    setCopiedId(entry.id);
    setNotice('密钥已复制到剪贴板。');
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopiedId(null), 1800);
  }

  function toggleReveal(id) {
    setRevealed((prev) => ({ ...prev, [id]: !prev[id] }));
  }

  return (
    <>
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">API 密钥</h1>
          <p className="page-sub">供客户端调用 /v1 接口；与面板登录密钥相互独立</p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setCreating(true);
              setFormError('');
            }}
          >
            <Icon name="plus" size={15} strokeWidth={2.2} />
            新建密钥
          </button>
        </div>
      </header>

      <div className="notice">
        <Icon name="info" size={16} />
        <p>
          <strong>PROXY_API_KEY</strong>（环境变量）只用于登录本管理面板；这里创建的密钥保存在服务端{' '}
          <span className="mono">data/apikeys.json</span>，用于 Anthropic / OpenAI / Gemini
          客户端调用。密钥可随时删除，删除后立即失效。
        </p>
      </div>

      {error ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>{error}</span>
        </div>
      ) : null}

      {notice ? (
        <div className="result-strip result-strip-ok" role="status">
          <Icon name="check" size={15} />
          <div className="result-strip-body">
            <p>{notice}</p>
          </div>
          <button
            type="button"
            className="result-strip-close"
            onClick={() => setNotice('')}
            aria-label="关闭提示"
          >
            <Icon name="x" size={14} />
          </button>
        </div>
      ) : null}

      {creating ? (
        <div className="card card-pad">
          <div className="field">
            <label className="field-label" htmlFor="key-name">
              密钥名称
            </label>
            <input
              id="key-name"
              className="input"
              value={newName}
              onChange={(e) => {
                setNewName(e.target.value);
                if (formError) setFormError('');
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleCreate();
                if (e.key === 'Escape') {
                  setCreating(false);
                  setNewName('');
                  setCustomKey('');
                  setFormError('');
                }
              }}
              placeholder="例如：Claude Code 本地开发"
              autoFocus
              aria-invalid={formError ? 'true' : undefined}
              aria-describedby={formError ? 'key-name-error' : 'key-name-hint'}
            />
            <p className="field-hint" id="key-name-hint">
              名称仅用于区分客户端，可以随时删除后重建。
            </p>
          </div>

          <div className="field" style={{ marginTop: 12 }}>
            <label className="field-label" htmlFor="key-custom">
              自定义密钥（可选）
            </label>
            <input
              id="key-custom"
              className="input font-mono"
              value={customKey}
              onChange={(e) => {
                setCustomKey(e.target.value);
                if (formError) setFormError('');
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleCreate();
              }}
              placeholder="留空自动生成 kp_ 开头的随机密钥"
              autoComplete="off"
            />
            <p className="field-hint">
              想把已有密钥（例如之前填在分发面板里的值）迁移过来，可直接粘贴；长度 16–128，不能含空格。
            </p>
          </div>

          {formError ? (
            <p className="feedback feedback-err" id="key-name-error" role="alert">
              {formError}
            </p>
          ) : null}

          <div style={{ display: 'flex', gap: 8, marginTop: 14 }}>
            <button
              type="button"
              className="btn btn-primary"
              onClick={handleCreate}
              disabled={busy || !newName.trim()}
              aria-busy={busy}
            >
              {busy ? <span className="spinner" /> : <Icon name="check" size={14} />}
              {busy ? '正在创建…' : '创建密钥'}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => {
                setCreating(false);
                setNewName('');
                setCustomKey('');
                setFormError('');
              }}
            >
              取消
            </button>
          </div>
        </div>
      ) : null}

      {loading ? (
        <div className="card" style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 10 }}>
          {[0, 1, 2].map((i) => (
            <div key={i} className="skeleton" style={{ height: 64 }} />
          ))}
        </div>
      ) : keys.length === 0 && !creating ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="key" size={20} />
          </span>
          <p className="empty-title">还没有 API 密钥</p>
          <p className="empty-text">创建一个密钥，供 Claude Code、OpenAI SDK 或 Gemini 客户端调用。</p>
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => setCreating(true)}
          >
            创建第一个密钥
          </button>
        </div>
      ) : (
        <div className="key-list">
          {keys.map((entry) => {
            const isRevealed = !!revealed[entry.id];
            const copied = copiedId === entry.id;
            return (
              <article key={entry.id} className="card key-card">
                <div className="key-head">
                  <div style={{ minWidth: 0 }}>
                    <h2 className="key-name">{entry.name}</h2>
                    <p className="key-value">{isRevealed ? entry.key : maskKey(entry.key)}</p>
                    <p className="key-meta">
                      {formatTime(entry.created_at)} 创建 · 已调用 {entry.requests || 0} 次
                      {entry.last_used_at ? ` · 最近使用 ${formatTime(entry.last_used_at)}` : ''}
                    </p>
                  </div>
                  <div className="key-actions">
                    <button
                      type="button"
                      className="btn btn-ghost btn-icon btn-sm"
                      onClick={() => toggleReveal(entry.id)}
                      aria-label={`${isRevealed ? '隐藏' : '显示'}密钥 ${entry.name}`}
                      title={isRevealed ? '隐藏' : '显示'}
                    >
                      <Icon name={isRevealed ? 'eyeOff' : 'eye'} size={15} />
                    </button>
                    <button
                      type="button"
                      className="btn btn-ghost btn-icon btn-sm"
                      onClick={() => handleCopy(entry)}
                      aria-label={copied ? `已复制密钥 ${entry.name}` : `复制密钥 ${entry.name}`}
                      title={copied ? '已复制' : '复制'}
                    >
                      <Icon name={copied ? 'check' : 'copy'} size={15} />
                    </button>
                    <button
                      type="button"
                      className="btn btn-ghost btn-icon btn-sm"
                      onClick={() => setConfirmId(confirmId === entry.id ? null : entry.id)}
                      aria-label={`删除密钥 ${entry.name}`}
                      title="删除"
                      style={{ color: 'var(--signal-danger)' }}
                    >
                      <Icon name="trash" size={15} />
                    </button>
                  </div>
                </div>

                {confirmId === entry.id ? (
                  <div className="inline-confirm" role="group" aria-label="确认删除密钥">
                    <span className="inline-confirm-msg">
                      删除后无法恢复，使用该密钥的客户端会立即收到 401。
                    </span>
                    <div className="inline-confirm-actions">
                      <button
                        type="button"
                        className="btn btn-sm btn-danger-solid"
                        onClick={() => handleDelete(entry.id)}
                        disabled={busy}
                      >
                        确认删除
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-secondary"
                        onClick={() => setConfirmId(null)}
                      >
                        取消
                      </button>
                    </div>
                  </div>
                ) : null}
              </article>
            );
          })}
        </div>
      )}

      <span className="visually-hidden" role="status">
        {copiedId ? '密钥已复制到剪贴板' : ''}
      </span>
    </>
  );
}
