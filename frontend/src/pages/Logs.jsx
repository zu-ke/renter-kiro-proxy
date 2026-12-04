import { useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest, errorMessage } from '../lib/api.js';

const PAGE_SIZE = 50;

function fmtTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

function fmtMs(ms) {
  if (ms === null || ms === undefined) return '—';
  if (ms < 1000) return `${ms} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

function fmtNum(n) {
  if (n === null || n === undefined) return '—';
  return Number(n).toLocaleString('zh-CN');
}

function shortId(id) {
  if (!id) return '—';
  return id.length > 8 ? `${id.slice(0, 8)}…` : id;
}

function pretty(text) {
  if (!text) return '';
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function StatBlock({ label, value, hint }) {
  return (
    <div className="log-stat">
      <span className="log-stat-label">{label}</span>
      <span className="log-stat-value">{value}</span>
      {hint ? <span className="log-stat-hint">{hint}</span> : null}
    </div>
  );
}

export function Logs({ apiKey }) {
  const [logs, setLogs] = useState([]);
  const [total, setTotal] = useState(0);
  const [stats, setStats] = useState(null);
  const [page, setPage] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [auto, setAuto] = useState(true);
  const [expanded, setExpanded] = useState(null);
  const [detail, setDetail] = useState(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);

  const [q, setQ] = useState('');
  const [protocol, setProtocol] = useState('');
  const [stream, setStream] = useState('');
  const [status, setStatus] = useState('');
  const [codes, setCodes] = useState('');
  const [errors, setErrors] = useState('');

  const [debounced, setDebounced] = useState({ q: '', codes: '', errors: '' });
  const timerRef = useRef(null);

  useEffect(() => {
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      setDebounced({ q, codes, errors });
      setPage(0);
    }, 300);
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [q, codes, errors]);

  const queryString = useCallback(() => {
    const p = new URLSearchParams();
    p.set('limit', String(PAGE_SIZE));
    p.set('offset', String(page * PAGE_SIZE));
    if (debounced.q) p.set('q', debounced.q);
    if (protocol) p.set('protocol', protocol);
    if (stream) p.set('stream', stream);
    if (status) p.set('status', status);
    if (debounced.codes) p.set('codes', debounced.codes);
    if (debounced.errors) p.set('errors', debounced.errors);
    return p.toString();
  }, [page, debounced, protocol, stream, status]);

  const load = useCallback(
    async ({ silent = false } = {}) => {
      if (!apiKey) return;
      if (!silent) setLoading(true);
      try {
        const [logData, statData] = await Promise.all([
          apiRequest(`/api/logs?${queryString()}`, { apiKey }),
          apiRequest('/api/logs/stats', { apiKey }),
        ]);
        setLogs(Array.isArray(logData?.logs) ? logData.logs : []);
        setTotal(logData?.total || 0);
        setStats(statData);
        setError('');
      } catch (e) {
        setError(errorMessage(e));
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [apiKey, queryString]
  );

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    if (!auto || !apiKey) return undefined;
    const t = setInterval(() => {
      if (!document.hidden) load({ silent: true });
    }, 5000);
    return () => clearInterval(t);
  }, [auto, apiKey, load]);

  function resetFilters() {
    setQ('');
    setProtocol('');
    setStream('');
    setStatus('');
    setCodes('');
    setErrors('');
    setPage(0);
  }

  async function toggleExpand(entry) {
    if (expanded === entry.id) {
      setExpanded(null);
      setDetail(null);
      return;
    }
    setExpanded(entry.id);
    setDetail(null);
    setDetailLoading(true);
    try {
      const full = await apiRequest(`/api/logs/${encodeURIComponent(entry.id)}`, { apiKey });
      setDetail(full);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setDetailLoading(false);
    }
  }

  async function handleClear() {
    setClearing(true);
    try {
      await apiRequest('/api/logs', { apiKey, method: 'DELETE' });
      setExpanded(null);
      setDetail(null);
      setPage(0);
      setConfirmClear(false);
      await load();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setClearing(false);
    }
  }

  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const activeStats = stats || {};

  return (
    <>
      <style>{`
        .log-toolbar { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
        .log-toolbar .input { min-width: 180px; }
        .log-filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 10px; margin-top: 12px; }
        .log-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; }
        .log-stat { background: var(--surface-raised, var(--surface)); border: 1px solid var(--separator);
          border-radius: var(--radius-md, 12px); padding: 12px 14px; display: flex; flex-direction: column; gap: 4px; }
        .log-stat-label { font-size: 0.75rem; color: var(--content-secondary); }
        .log-stat-value { font-size: 1.35rem; font-weight: 650; font-variant-numeric: tabular-nums; }
        .log-stat-hint { font-size: 0.7rem; color: var(--content-tertiary, var(--content-secondary)); }
        .log-table { width: 100%; overflow-x: auto; }
        .log-row { display: grid; grid-template-columns: 115px minmax(150px, 1.2fr) minmax(120px, 1fr) 78px 66px 96px 82px 90px 88px minmax(90px, 1fr);
          gap: 10px; align-items: center; padding: 10px 14px; border-top: 1px solid var(--separator);
          font-size: 0.8125rem; cursor: pointer; }
        .log-row:hover { background: var(--fill-quaternary, rgba(0,0,0,0.03)); }
        .log-row > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
        .log-row em { display: block; font-style: normal; font-size: 0.7rem; color: var(--content-secondary); }
        .log-row-head { display: grid; grid-template-columns: 115px minmax(150px, 1.2fr) minmax(120px, 1fr) 78px 66px 96px 82px 90px 88px minmax(90px, 1fr);
          gap: 10px; padding: 10px 14px; font-size: 0.7rem; color: var(--content-secondary);
          text-transform: uppercase; letter-spacing: 0.04em; }
        .log-detail { padding: 12px 14px 16px; background: var(--fill-quaternary, rgba(0,0,0,0.025));
          border-top: 1px solid var(--separator); font-size: 0.8125rem; }
        .log-detail-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 8px 16px; margin-bottom: 10px; }
        .log-kv { min-width: 0; }
        .log-kv b { display: block; font-size: 0.7rem; font-weight: 500; color: var(--content-secondary); }
        .log-kv span { font-variant-numeric: tabular-nums; }
        .log-attempt { display: flex; flex-wrap: wrap; gap: 8px; align-items: baseline; padding: 6px 0; border-top: 1px dashed var(--separator); }
        .log-pre { margin: 6px 0 0; padding: 10px 12px; max-height: 260px; overflow: auto; white-space: pre-wrap; word-break: break-word;
          background: var(--surface-sunken, var(--fill-quaternary, #f6f6f8)); border-radius: 8px; font-size: 0.75rem;
          font-family: ui-monospace, "SF Mono", monospace; }
        .log-codes { display: inline-flex; gap: 4px; flex-wrap: wrap; }
        .log-type-badge { font-size: 0.7rem; padding: 2px 6px; }
        @media (max-width: 900px) {
          .log-row, .log-row-head { grid-template-columns: 92px minmax(120px, 1fr) 66px 84px 76px 80px; }
          .log-col-hide, .log-col-type { display: none; }
        }
      `}</style>

      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">使用日志</h1>
          <p className="page-sub">每次调用的账号、token、耗时、重试与请求/响应内容</p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setAuto((v) => !v)}
            aria-pressed={auto}
          >
            <Icon name={auto ? 'pause' : 'play'} size={14} />
            {auto ? '自动刷新中' : '已暂停'}
          </button>
          <button
            type="button"
            className="btn btn-danger"
            onClick={() => setConfirmClear(true)}
          >
            <Icon name="trash" size={14} />
            清空日志
          </button>
        </div>
      </header>

      <div className="log-stats" style={{ marginBottom: 14 }}>
        <StatBlock label="RPM（近 60 秒）" value={fmtNum(activeStats.rpm)} />
        <StatBlock label="TPM（近 60 秒）" value={fmtNum(activeStats.tpm)} hint="token 为本地估算" />
        <StatBlock label="成功率" value={`${Math.round((activeStats.success_rate || 0) * 100)}%`} />
        <StatBlock
          label="缓存命中率"
          value={activeStats.cache_tracked ? `${Math.round((activeStats.cache_hit_rate || 0) * 100)}%` : '—'}
          hint={activeStats.cache_tracked ? '网关按前缀复用估算，上游返回时优先采用上游值' : '暂无缓存统计'}
        />
      </div>

      {error ? (
        <div className="result-strip result-strip-err" role="alert" style={{ marginBottom: 12 }}>
          <Icon name="alert" size={15} />
          <span>{error}</span>
        </div>
      ) : null}

      {confirmClear ? (
        <div className="card card-pad" style={{ marginBottom: 12 }}>
          <p style={{ marginTop: 0 }}>确定清空全部使用日志？此操作不可恢复。</p>
          <div style={{ display: 'flex', gap: 8 }}>
            <button type="button" className="btn btn-danger-solid btn-sm" onClick={handleClear} disabled={clearing}>
              {clearing ? <span className="spinner" /> : <Icon name="trash" size={14} />}
              确认清空
            </button>
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setConfirmClear(false)}>
              取消
            </button>
          </div>
        </div>
      ) : null}

      <div className="card card-pad" style={{ marginBottom: 14 }}>
        <div className="log-toolbar">
          <input
            className="input"
            style={{ flex: '1 1 260px' }}
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="搜索模型 / 账号 / 错误信息"
            aria-label="搜索日志"
          />
          <button type="button" className="btn btn-ghost btn-sm" onClick={resetFilters}>
            重置筛选
          </button>
        </div>
        <div className="log-filters">
          <select className="input" value={protocol} onChange={(e) => { setProtocol(e.target.value); setPage(0); }} aria-label="协议">
            <option value="">全部协议</option>
            <option value="anthropic">Anthropic</option>
            <option value="openai">OpenAI</option>
            <option value="gemini">Gemini</option>
          </select>
          <select className="input" value={stream} onChange={(e) => { setStream(e.target.value); setPage(0); }} aria-label="流式">
            <option value="">全部模式</option>
            <option value="true">流式</option>
            <option value="false">非流式</option>
          </select>
          <select className="input" value={status} onChange={(e) => { setStatus(e.target.value); setPage(0); }} aria-label="状态">
            <option value="">全部状态</option>
            <option value="success">成功</option>
            <option value="error">失败</option>
          </select>
          <input
            className="input"
            value={codes}
            onChange={(e) => setCodes(e.target.value)}
            placeholder="状态码，如 400,429,500"
            aria-label="状态码筛选"
          />
          <input
            className="input"
            value={errors}
            onChange={(e) => setErrors(e.target.value)}
            placeholder="错误关键字，逗号分隔"
            aria-label="错误模糊筛选"
          />
        </div>
        <p className="field-hint" style={{ marginTop: 8 }}>
          错误关键字支持多个，逗号分隔，对重试错误、最终错误和状态码做模糊匹配。
        </p>
      </div>

      <div className="card" style={{ overflow: 'hidden' }}>
        <div className="log-row-head" aria-hidden="true">
          <span>时间</span>
          <span>模型 / 协议</span>
          <span>账号</span>
          <span>状态</span>
          <span>类型</span>
          <span>Tokens 入/出</span>
          <span className="log-col-hide">首字</span>
          <span>总耗时</span>
          <span className="log-col-hide">速度</span>
          <span>重试 / 错误</span>
        </div>

        {loading ? (
          <div style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 8 }}>
            {[0, 1, 2, 3, 4].map((i) => (
              <div key={i} className="skeleton" style={{ height: 42 }} />
            ))}
          </div>
        ) : logs.length === 0 ? (
          <div className="empty" style={{ padding: '40px 16px' }}>
            <span className="empty-icon">
              <Icon name="clock" size={20} />
            </span>
            <p className="empty-title">还没有调用日志</p>
            <p className="empty-text">发起一次 /v1/messages、/v1/chat/completions 或 Gemini 请求后，这里会显示明细。</p>
          </div>
        ) : (
          logs.map((e) => (
            <div key={e.id}>
              <div
                className="log-row"
                role="button"
                tabIndex={0}
                onClick={() => toggleExpand(e)}
                onKeyDown={(ev) => {
                  if (ev.key === 'Enter' || ev.key === ' ') {
                    ev.preventDefault();
                    toggleExpand(e);
                  }
                }}
                aria-expanded={expanded === e.id}
              >
                <span>{fmtTime(e.time)}</span>
                <span>
                  <strong>{e.model || '—'}</strong>
                  <em>{e.protocol}</em>
                </span>
                <span title={e.account_id}>
                  {shortId(e.account_id)}
                  <em>{e.account_email || ''}</em>
                </span>
                <span>
                  <span
                    className={`badge ${e.success ? 'badge-ok' : 'badge-neutral'}`}
                    style={e.success ? undefined : { color: 'var(--signal-danger)' }}
                  >
                    {e.http_status}
                  </span>
                </span>
                <span>
                  <span className="badge badge-neutral log-type-badge">{e.stream ? '流式' : '非流式'}</span>
                </span>
                <span title={e.tokens_estimated ? '本地估算' : '上游返回'}>
                  {fmtNum(e.input_tokens)} / {fmtNum(e.output_tokens)}
                  {e.tokens_estimated ? <em>≈ 估算</em> : null}
                </span>
                <span className="log-col-hide">{e.stream ? fmtMs(e.first_token_ms) : '—'}</span>
                <span>{fmtMs(e.total_ms)}</span>
                <span className="log-col-hide">{e.speed_tps ? `${e.speed_tps.toFixed(1)} t/s` : '—'}</span>
                <span>
                  {(e.retry_codes || []).length > 0 ? (
                    <span className="log-codes">
                      {(e.retry_codes || []).map((c) => (
                        <span key={c} className="badge badge-neutral" title="重试状态码">{c}</span>
                      ))}
                    </span>
                  ) : null}
                  {(e.no_retry_codes || []).length > 0 ? (
                    <span className="log-codes">
                      {(e.no_retry_codes || []).map((c) => (
                        <span key={`n${c}`} className="badge badge-neutral" title="不重试状态码">{c}</span>
                      ))}
                    </span>
                  ) : null}
                  {!e.success && e.error ? <em style={{ color: 'var(--signal-danger)' }}>{e.error.slice(0, 60)}</em> : null}
                </span>
              </div>

              {expanded === e.id ? (
                <div className="log-detail">
                  {detailLoading ? (
                    <p style={{ margin: 0 }}>正在加载详情…</p>
                  ) : (
                    <>
                      <div className="log-detail-grid">
                        <div className="log-kv"><b>输入 / 输出 / 缓存读 / 缓存写</b><span>{`${fmtNum((detail || e).input_tokens)} / ${fmtNum((detail || e).output_tokens)} / ${fmtNum((detail || e).cache_read_tokens)} / ${fmtNum((detail || e).cache_write_tokens)}`}</span></div>
                        <div className="log-kv"><b>首字耗时</b><span>{fmtMs((detail || e).first_token_ms)}</span></div>
                        <div className="log-kv"><b>正文耗时</b><span>{fmtMs((detail || e).body_ms)}</span></div>
                        <div className="log-kv"><b>{e.stream ? '总耗时' : '非流耗时'}</b><span>{fmtMs((detail || e).total_ms)}</span></div>
                        <div className="log-kv"><b>输出速度</b><span>{(detail || e).speed_tps ? `${(detail || e).speed_tps.toFixed(2)} t/s` : '—'}</span></div>
                        <div className="log-kv"><b>Credits</b><span>{(detail || e).credits ? (detail || e).credits.toFixed(6) : '—'}</span></div>
                        {(detail || e).structured ? (
                          <div className="log-kv">
                            <b>结构化输出</b>
                            <span>{(detail || e).structured_error ? '校验失败' : ((detail || e).structured_valid ? '校验通过' : '工具调用分支')}</span>
                          </div>
                        ) : null}
                      </div>

                      {(detail || e).structured_error ? (
                        <p style={{ margin: '0 0 10px', color: 'var(--signal-danger)', wordBreak: 'break-word' }}>
                          结构化校验：{(detail || e).structured_error}
                        </p>
                      ) : null}

                      {(detail || e).attempts?.length ? (
                        <div style={{ marginBottom: 10 }}>
                          <b style={{ fontSize: '0.75rem', color: 'var(--content-secondary)' }}>账号尝试</b>
                          {(detail || e).attempts.map((a, i) => (
                            <div className="log-attempt" key={`${a.account_id}-${i}`}>
                              <span className="badge badge-neutral">{a.status || 'ERR'}</span>
                              <span>{shortId(a.account_id)}</span>
                              <span style={{ color: 'var(--content-secondary)' }}>{a.retried ? '已重试' : '未重试'} · {fmtMs(a.duration_ms)}</span>
                              {a.error ? <span style={{ color: 'var(--signal-danger)', wordBreak: 'break-all' }}>{a.error}</span> : null}
                            </div>
                          ))}
                        </div>
                      ) : null}

                      {(detail || e).retry_errors?.length ? (
                        <p style={{ margin: '6px 0', color: 'var(--signal-danger)' }}>
                          重试错误：{(detail || e).retry_errors.join(' | ')}
                        </p>
                      ) : null}
                      {(detail || e).error ? (
                        <p style={{ margin: '6px 0', color: 'var(--signal-danger)' }}>错误：{(detail || e).error}</p>
                      ) : null}

                      <div className="log-kv"><b>请求体</b></div>
                      <pre className="log-pre">{pretty((detail || e).request_body) || '(空)'}</pre>
                      <div className="log-kv" style={{ marginTop: 8 }}><b>响应体</b></div>
                      <pre className="log-pre">{pretty((detail || e).response_body) || '(空)'}</pre>
                    </>
                  )}
                </div>
              ) : null}
            </div>
          ))
        )}
      </div>

      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: 12, gap: 12 }}>
        <span style={{ fontSize: '0.8125rem', color: 'var(--content-secondary)' }}>
          共 {fmtNum(total)} 条 · 第 {page + 1} / {pageCount} 页
        </span>
        <div style={{ display: 'flex', gap: 8 }}>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={() => setPage((p) => Math.max(0, p - 1))}
            disabled={page === 0}
          >
            上一页
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={() => setPage((p) => Math.min(pageCount - 1, p + 1))}
            disabled={page >= pageCount - 1}
          >
            下一页
          </button>
        </div>
      </div>
    </>
  );
}
