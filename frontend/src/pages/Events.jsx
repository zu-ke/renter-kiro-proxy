import { useCallback, useEffect, useMemo, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest, errorMessage } from '../lib/api.js';
import { maskEmail } from '../lib/format.js';

const POLL_MS = 5000;
const EVENT_LIMIT = 200;

const FILTERS = [
  { id: 'all', label: '全部' },
  { id: 'request', label: '请求' },
  { id: 'account', label: '账号' },
  { id: 'admin', label: '管理' },
  { id: 'quota', label: '额度' },
  { id: 'proxy', label: '代理' },
];

const LEVEL_META = {
  info: { label: '信息', cls: 'accent', icon: 'info' },
  warn: { label: '警告', cls: 'warning', icon: 'alert' },
  error: { label: '错误', cls: 'danger', icon: 'alert' },
};

const TYPE_LABELS = {
  request: '请求',
  account: '账号',
  admin: '管理',
  quota: '额度',
  proxy: '代理',
};

function formatTime(value) {
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleTimeString('zh-CN', {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

export function Events({ apiKey }) {
  const [events, setEvents] = useState([]);
  const [loading, setLoading] = useState(true);
  const [manualBusy, setManualBusy] = useState(false);
  const [auto, setAuto] = useState(true);
  const [filter, setFilter] = useState('all');
  const [error, setError] = useState(null);
  const [updatedAt, setUpdatedAt] = useState(null);

  const load = useCallback(
    async ({ silent = false, manual = false } = {}) => {
      if (!apiKey) return;
      if (!silent) setLoading(true);
      if (manual) {
        setManualBusy(true);
        setError(null);
      }
      try {
        const data = await apiRequest(`/api/events?limit=${EVENT_LIMIT}`, { apiKey });
        setEvents(Array.isArray(data?.events) ? data.events : []);
        setError(null);
        setUpdatedAt(new Date());
      } catch (e) {
        setError(errorMessage(e));
      } finally {
        if (!silent) setLoading(false);
        if (manual) setManualBusy(false);
      }
    },
    [apiKey]
  );

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    if (!auto) return undefined;
    const timer = setInterval(() => {
      if (!document.hidden) load({ silent: true });
    }, POLL_MS);
    return () => clearInterval(timer);
  }, [auto, load]);

  const filtered = useMemo(
    () => (filter === 'all' ? events : events.filter((event) => event.type === filter)),
    [events, filter]
  );

  const autoLabel = auto ? '自动刷新每 5 秒' : '自动刷新已暂停';

  return (
    <>
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">诊断</h1>
          <p className="page-sub">
            运行事件流 · {autoLabel} · 显示最近 {EVENT_LIMIT} 条
          </p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => load({ manual: true })}
            disabled={manualBusy || loading}
            aria-busy={manualBusy}
          >
            {manualBusy ? <span className="spinner" /> : <Icon name="refresh" size={14} />}
            刷新
          </button>
        </div>
      </header>

      <section className="card events-toolbar" aria-label="事件流控制">
        <div className="segmented events-filters" role="group" aria-label="按事件类型筛选">
          {FILTERS.map((item) => (
            <button
              key={item.id}
              type="button"
              aria-pressed={filter === item.id}
              onClick={() => setFilter(item.id)}
            >
              {item.label}
            </button>
          ))}
        </div>
        <div className="events-toolbar-side">
          <span className="events-updated">
            {updatedAt ? `更新于 ${formatTime(updatedAt)}` : '尚未更新'}
          </span>
          <div className="events-auto">
            <span id="events-auto-label">自动刷新（5 秒）</span>
            <button
              type="button"
              className="switch"
              role="switch"
              aria-checked={auto}
              aria-pressed={auto}
              aria-labelledby="events-auto-label"
              onClick={() => setAuto((v) => !v)}
            />
          </div>
        </div>
      </section>

      {error && events.length > 0 ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>事件流刷新失败：{error} 当前展示的是上一次数据。</span>
        </div>
      ) : null}

      {loading && events.length === 0 ? (
        <div className="card events-card" aria-busy="true">
          <div className="events-skeleton">
            {[0, 1, 2, 3, 4].map((i) => (
              <div key={i} className="skeleton" style={{ height: 34 }} />
            ))}
          </div>
        </div>
      ) : error && events.length === 0 ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="alert" size={20} />
          </span>
          <p className="empty-title">事件流加载失败</p>
          <p className="empty-text">请检查后端服务与网络连接，然后重试。</p>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => load()}>
            重试
          </button>
        </div>
      ) : events.length === 0 ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="activity" size={20} />
          </span>
          <p className="empty-title">暂无事件</p>
          <p className="empty-text">暂无事件，发生请求或管理操作后会出现在这里。</p>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="activity" size={20} />
          </span>
          <p className="empty-title">当前筛选下没有事件</p>
          <p className="empty-text">换一个类型，或切换回「全部」查看最近的事件。</p>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => setFilter('all')}>
            查看全部事件
          </button>
        </div>
      ) : (
        <div className="card events-card">
          <div className="event-list-head" aria-hidden="true">
            <span>时间</span>
            <span>级别</span>
            <span>类型</span>
            <span>账号</span>
            <span>消息</span>
          </div>
          <ul className="event-list">
            {filtered.map((event, index) => {
              const level = LEVEL_META[event.level] || {
                label: event.level || '未知',
                cls: 'neutral',
                icon: 'info',
              };
              return (
                <li className="event-row" key={`${event.time || ''}-${index}`}>
                  <time className="event-time" dateTime={event.time || undefined}>
                    {formatTime(event.time)}
                  </time>
                  <span className="event-level">
                    <span className={`badge badge-${level.cls}`}>
                      <Icon name={level.icon} size={12} strokeWidth={2.2} />
                      {level.label}
                    </span>
                  </span>
                  <span className="event-type">{TYPE_LABELS[event.type] || event.type || '—'}</span>
                  <span className="event-account" title={event.account || undefined}>
                    {event.account ? maskEmail(event.account) : '—'}
                  </span>
                  <span className="event-message">{event.message || '—'}</span>
                </li>
              );
            })}
          </ul>
        </div>
      )}

      <span className="visually-hidden" role="status">
        {updatedAt ? `事件流已更新，当前显示 ${filtered.length} 条` : ''}
      </span>
    </>
  );
}
