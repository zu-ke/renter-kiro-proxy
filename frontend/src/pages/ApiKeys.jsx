import { useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { copyText } from '../lib/clipboard.js';

const STORAGE_KEY = 'kiro_local_api_keys';

function loadKeys() {
  try {
    const parsed = JSON.parse(localStorage.getItem(STORAGE_KEY) || '[]');
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

function saveKeys(keys) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(keys));
  } catch {
    /* 隐私模式下写入失败时保留本次会话内存状态 */
  }
}

function uid() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `key_${Date.now()}_${Math.random().toString(16).slice(2)}`;
}

function generateKey() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  const hex = Array.from(bytes)
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('');
  return `kp_${hex}`;
}

function maskKey(key) {
  if (!key) return '—';
  if (key.length <= 10) return key;
  return `${key.slice(0, 7)}••••••••••••${key.slice(-4)}`;
}

function formatDate(value) {
  if (!value) return '—';
  const d = new Date(value);
  return Number.isNaN(d.getTime())
    ? '—'
    : d.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });
}

export function ApiKeys() {
  const [keys, setKeys] = useState(loadKeys);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [formError, setFormError] = useState('');
  const [revealed, setRevealed] = useState({});
  const [copiedId, setCopiedId] = useState(null);
  const [confirmId, setConfirmId] = useState(null);
  const [notice, setNotice] = useState('');
  const timerRef = useRef(null);

  useEffect(
    () => () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    },
    []
  );

  function handleCreate() {
    const name = newName.trim();
    if (!name) {
      setFormError('请先给密钥起一个名字，例如「Claude Code 本地开发」。');
      return;
    }
    const entry = {
      id: uid(),
      name,
      key: generateKey(),
      createdAt: new Date().toISOString(),
      lastUsed: null,
    };
    const next = [entry, ...keys];
    setKeys(next);
    saveKeys(next);
    setRevealed((prev) => ({ ...prev, [entry.id]: true }));
    setNewName('');
    setFormError('');
    setCreating(false);
    setNotice('密钥已创建。请复制并妥善保存；删除后无法恢复。');
  }

  function handleDelete(id) {
    const next = keys.filter((k) => k.id !== id);
    setKeys(next);
    saveKeys(next);
    setConfirmId(null);
    setNotice('密钥已删除。使用该密钥的客户端会立即失去本地标识。');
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
          <p className="page-sub">本地生成并保存，用于区分不同的客户端</p>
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
          这些密钥保存在浏览器本地（localStorage），仅用于标识不同客户端；代理鉴权仍然使用登录时输入的{' '}
          <strong>PROXY_API_KEY</strong>。
        </p>
      </div>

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
            <div className="input-with-action">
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
                    setFormError('');
                  }
                }}
                placeholder="例如：Claude Code 本地开发"
                autoFocus
                aria-invalid={formError ? 'true' : undefined}
                aria-describedby={formError ? 'key-name-error' : 'key-name-hint'}
              />
              <button
                type="button"
                className="btn btn-primary"
                onClick={handleCreate}
                disabled={!newName.trim()}
              >
                创建
              </button>
              <button
                type="button"
                className="btn btn-secondary"
                onClick={() => {
                  setCreating(false);
                  setNewName('');
                  setFormError('');
                }}
              >
                取消
              </button>
            </div>
            <p className="field-hint" id="key-name-hint">
              名称只用于本地识别，可以随时删除后重建。
            </p>
            {formError ? (
              <p className="feedback feedback-err" id="key-name-error" role="alert">
                {formError}
              </p>
            ) : null}
          </div>
        </div>
      ) : null}

      {keys.length === 0 && !creating ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="key" size={20} />
          </span>
          <p className="empty-title">还没有 API 密钥</p>
          <p className="empty-text">创建一个本地密钥，用于区分不同的客户端应用。</p>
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
                      {formatDate(entry.createdAt)} 创建
                      {entry.lastUsed ? ` · 最后使用 ${formatDate(entry.lastUsed)}` : ''}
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
                      删除后无法恢复，使用该密钥的客户端会失去本地标识。
                    </span>
                    <div className="inline-confirm-actions">
                      <button
                        type="button"
                        className="btn btn-sm btn-danger-solid"
                        onClick={() => handleDelete(entry.id)}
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
