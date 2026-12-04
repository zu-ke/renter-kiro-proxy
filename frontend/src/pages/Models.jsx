import { useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest, errorMessage } from '../lib/api.js';
import { copyText } from '../lib/clipboard.js';

function formatFetched(iso) {
  if (!iso) return null;
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function formatTokens(n) {
  if (!n || n <= 0) return '—';
  return n.toLocaleString('zh-CN');
}

const INPUT_TYPE_LABELS = {
  TEXT: '文本',
  IMAGE: '图片',
  DOCUMENT: '文档',
  VIDEO: '视频',
  AUDIO: '音频',
};

function formatRate(model) {
  const multiplier = Number(model?.rate_multiplier);
  if (!Number.isFinite(multiplier) || multiplier <= 0) return '—';
  return `${multiplier} × ${model?.rate_unit || 'Credit'}`;
}

function formatInputTypes(types) {
  if (!Array.isArray(types) || types.length === 0) return '文本';
  return types.map((type) => INPUT_TYPE_LABELS[type] || type).join('+');
}

export function Models({ apiKey }) {
  const [models, setModels] = useState([]);
  const [restricted, setRestricted] = useState(false);
  const [enabled, setEnabled] = useState({});
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(null);
  const [notice, setNotice] = useState('');
  const [fetchedAt, setFetchedAt] = useState(null);
  const [copiedId, setCopiedId] = useState(null);
  const timerRef = useRef(null);

  const load = useCallback(async () => {
    if (!apiKey) return;
    setLoading(true);
    setError(null);
    try {
      const data = await apiRequest('/api/models', { apiKey });
      const list = Array.isArray(data?.models) ? data.models : [];
      const map = {};
      for (const m of list) map[m.id] = !!m.enabled;
      setModels(list);
      setRestricted(!!data?.restricted);
      setEnabled(map);
      setFetchedAt(data?.fetched_at || null);
      setDirty(false);
      if (data?.last_error) {
        setError(`目录同步失败：${data.last_error}。当前显示的是上一次成功获取的结果。`);
      }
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

  async function handleRefresh() {
    setRefreshing(true);
    setError(null);
    setNotice('');
    try {
      const res = await apiRequest('/api/models/refresh', { apiKey, method: 'POST' });
      if (res && res.success === false) {
        setError(`拉取失败：${res.error || '未知原因'}。请确认账号池中有可用账号。`);
      } else {
        setNotice('已从 Kiro 重新拉取模型目录');
        await load();
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setRefreshing(false);
    }
  }

  function toggle(id) {
    setEnabled((prev) => ({ ...prev, [id]: !prev[id] }));
    setDirty(true);
    setNotice('');
  }

  async function handleSave(mode) {
    setSaving(true);
    setError(null);
    setNotice('');
    try {
      if (mode === 'all') {
        await apiRequest('/api/models', {
          apiKey,
          method: 'PUT',
          body: { allow_all: true },
        });
        setRestricted(false);
        setNotice('已允许下游调用全部模型');
      } else {
        const ids = models.filter((m) => enabled[m.id]).map((m) => m.id);
        await apiRequest('/api/models', {
          apiKey,
          method: 'PUT',
          body: { enabled: ids },
        });
        setRestricted(true);
        setNotice(`白名单已保存：${ids.length} 个模型可被下游调用`);
      }
      setDirty(false);
      await load();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  }

  async function handleCopy(id) {
    const ok = await copyText(id);
    if (!ok) return;
    setCopiedId(id);
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopiedId(null), 1600);
  }

  const enabledCount = models.filter((m) => enabled[m.id]).length;

  return (
    <>
      <style>{`
        .model-row {
          display: flex; align-items: center; gap: 16px;
          padding: 14px 16px;
        }
        .model-row + .model-row { border-top: 1px solid var(--separator); }
        .model-main { flex: 1; min-width: 0; }
        .model-title { font-size: 0.9375rem; font-weight: 600; font-family: ui-monospace, "SF Mono", monospace; }
        .model-sub { font-size: 0.75rem; color: var(--content-secondary); margin-top: 3px; }
        .model-list-head {
          display: flex; justify-content: space-between; align-items: center;
          padding: 12px 16px; border-bottom: 1px solid var(--separator);
          font-size: 0.8125rem; color: var(--content-secondary);
        }
      `}</style>

      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">模型列表</h1>
          <p className="page-sub">
            {loading
              ? '正在从 Kiro 拉取模型目录…'
              : restricted
                ? `白名单模式：${enabledCount} / ${models.length} 个模型对下游开放`
                : `全部 ${models.length} 个模型对下游开放`}
            {fetchedAt ? ` · 目录更新于 ${formatFetched(fetchedAt)}` : ''}
          </p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={handleRefresh}
            disabled={refreshing || loading}
            aria-busy={refreshing}
          >
            {refreshing ? <span className="spinner" /> : <Icon name="refresh" size={14} />}
            重新拉取
          </button>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => handleSave('list')}
            disabled={saving || loading || !dirty}
          >
            {saving ? <span className="spinner" /> : <Icon name="check" size={14} />}
            保存白名单
          </button>
        </div>
      </header>

      <div className="notice">
        <Icon name="info" size={16} />
        <p>
          <strong>额度说明：</strong>
          Kiro 只提供账号级额度（Credit），模型级为每次调用的消耗倍率；账号剩余额度在「账号管理」查看。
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
          <span>{notice}</span>
        </div>
      ) : null}

      <div className="card" style={{ overflow: 'hidden' }}>
        <div className="model-list-head">
          <span>下拉开关控制下游能否通过 /v1/models 看到并调用该模型</span>
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            onClick={() => handleSave('all')}
            disabled={saving || loading || !restricted}
          >
            恢复为全部允许
          </button>
        </div>

        {loading ? (
          <div style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 10 }}>
            {[0, 1, 2, 3].map((i) => (
              <div key={i} className="skeleton" style={{ height: 56 }} />
            ))}
          </div>
        ) : models.length === 0 ? (
          <div className="empty" style={{ padding: '36px 16px' }}>
            <span className="empty-icon">
              <Icon name="models" size={20} />
            </span>
            <p className="empty-title">没有拿到模型目录</p>
            <p className="empty-text">
              模型目录需要账号池中至少有一个可用账号（含 profileArn）。添加账号后点击「重新拉取」。
            </p>
            <button type="button" className="btn btn-secondary btn-sm" onClick={handleRefresh}>
              重新拉取
            </button>
          </div>
        ) : (
          models.map((m) => (
            <div key={m.id} className="model-row">
              <button
                type="button"
                className="switch"
                role="switch"
                aria-checked={!!enabled[m.id]}
                aria-pressed={!!enabled[m.id]}
                aria-label={`${enabled[m.id] ? '禁用' : '启用'}模型 ${m.client_id}`}
                onClick={() => toggle(m.id)}
              />
              <div className="model-main">
                <div className="model-title">{m.client_id}</div>
                <div className="model-sub">
                  上游 ID {m.id} · 消耗倍率 {formatRate(m)} · 输入 {formatInputTypes(m.input_types)}
                  {m.max_input_tokens || m.max_output_tokens
                    ? ` · 上下文 ${formatTokens(m.max_input_tokens)} / 输出 ${formatTokens(m.max_output_tokens)}`
                    : ''}
                </div>
              </div>
              <span className={`badge ${enabled[m.id] ? 'badge-ok' : 'badge-neutral'}`}>
                {enabled[m.id] ? '开放' : '已关闭'}
              </span>
              <button
                type="button"
                className="btn btn-ghost btn-icon btn-sm"
                onClick={() => handleCopy(m.client_id)}
                aria-label={`复制模型 ID ${m.client_id}`}
                title={copiedId === m.id ? '已复制' : '复制模型 ID'}
              >
                <Icon name={copiedId === m.id ? 'check' : 'copy'} size={14} />
              </button>
            </div>
          ))
        )}
      </div>
    </>
  );
}
