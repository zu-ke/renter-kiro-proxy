import { useState } from 'react';
import { Icon } from './Icons.jsx';
import { DiagnoseModal } from './DiagnoseModal.jsx';
import { errorMessage } from '../lib/api.js';
import { maskEmail, proxyHost } from '../lib/format.js';

const STATUS_META = {
  active: { label: '正常', cls: 'success', icon: 'check' },
  cooling: { label: '冷却中', cls: 'warning', icon: 'clock' },
  disabled: { label: '已禁用', cls: 'neutral', icon: 'pause' },
};

function parseDate(value) {
  if (!value) return null;
  if (typeof value === 'number') {
    return new Date(value < 1e12 ? value * 1000 : value);
  }
  if (typeof value === 'string' && /^\d+$/.test(value)) {
    const n = Number(value);
    return new Date(n < 1e12 ? n * 1000 : n);
  }
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? null : d;
}

function validDate(value) {
  const d = parseDate(value);
  if (!d) return null;
  const year = d.getFullYear();
  return year >= 1970 && year <= 9999 ? d : null;
}

function formatDate(value) {
  const d = validDate(value);
  if (!d) return '—';
  return d.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });
}

function formatNumber(value, digits = 0) {
  if (value === null || value === undefined || Number.isNaN(Number(value))) return '—';
  return Number(value).toLocaleString('zh-CN', {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
}

function formatPercent(rate, total) {
  if (!total) return '—';
  if (rate === null || rate === undefined || Number.isNaN(Number(rate))) return '—';
  return `${(Number(rate) * 100).toFixed(1)}%`;
}

export function AccountCard({
  account,
  onTest,
  onRefresh,
  onQuota,
  onDiagnose,
  onSetProxy,
  onDelete,
  onSetEnabled,
}) {
  const [busy, setBusy] = useState(null); // test | refresh | quota | toggle | delete
  const [confirm, setConfirm] = useState(null); // disable | delete
  const [feedback, setFeedback] = useState(null); // { tone, text, hint }
  const [proxyOpen, setProxyOpen] = useState(false);
  const [proxyValue, setProxyValue] = useState(account.proxy_url || '');
  const [proxyOverride, setProxyOverride] = useState(null); // 保存后立即反映，无需等待列表刷新
  const [proxyBusy, setProxyBusy] = useState(false);
  const [proxyFeedback, setProxyFeedback] = useState(null);
  const [diagnoseOpen, setDiagnoseOpen] = useState(false);

  const status = STATUS_META[account.status] || {
    label: account.status || '未知',
    cls: 'neutral',
    icon: 'info',
  };
  const quota = account.quota;
  const quotaLimit = quota && Number(quota.limit) > 0 ? Number(quota.limit) : 0;
  const quotaUsed = quota ? Number(quota.used) || 0 : 0;
  const quotaPct = quotaLimit > 0 ? Math.min(Math.max((quotaUsed / quotaLimit) * 100, 0), 100) : 0;
  const quotaTone = quotaPct >= 90 ? 'danger' : quotaPct >= 70 ? 'warning' : 'accent';
  const quotaUnit = quota?.unit || 'Credits';
  const proxyUrl = proxyOverride !== null ? proxyOverride : account.proxy_url || '';
  const proxyLabel = proxyUrl ? proxyHost(proxyUrl) : '直连';

  const failStreak = Number(account.consecutive_fails) || 0;
  const successLabel = formatPercent(account.success_rate, account.total_requests);
  const latency = Number(account.avg_latency_ms) || 0;

  function report(tone, text, hint) {
    setFeedback({ tone, text, hint });
  }

  async function handleTest() {
    setBusy('test');
    setConfirm(null);
    try {
      const result = await onTest(account.id);
      if (result?.success) {
        report('ok', '测试成功', '账号可以正常返回上游响应。');
      } else {
        report(
          'err',
          `测试失败：${result?.error || '上游未返回原因。'}`,
          '请先刷新令牌；如果仍然失败，检查账号是否已过期或被上游限制。'
        );
      }
    } catch (e) {
      report('err', `测试失败：${errorMessage(e)}`, '请确认后端服务可访问，然后重试。');
    } finally {
      setBusy(null);
    }
  }

  async function handleRefresh() {
    setBusy('refresh');
    setConfirm(null);
    try {
      const result = await onRefresh(account.id);
      if (result?.success) {
        report('ok', '令牌已刷新', '账号凭证已更新，可以重新测试连接。');
      } else {
        report(
          'err',
          `刷新失败：${result?.error || '上游未返回原因。'}`,
          '请检查该账号的 refresh token 是否仍然有效，必要时重新导入账号。'
        );
      }
    } catch (e) {
      report('err', `刷新失败：${errorMessage(e)}`, '请确认后端服务可访问，然后重试。');
    } finally {
      setBusy(null);
    }
  }

  async function handleQuota() {
    setBusy('quota');
    setConfirm(null);
    try {
      const result = await onQuota(account.id);
      if (result?.success) {
        report('ok', '额度已刷新', '额度数据已更新。');
      } else {
        report(
          'err',
          `刷新额度失败：${result?.error || '上游未返回原因。'}`,
          '请先确认账号未被禁用；如果仍然失败，点击「诊断」逐项排查。'
        );
      }
    } catch (e) {
      report('err', `刷新额度失败：${errorMessage(e)}`, '请确认后端服务可访问，然后重试。');
    } finally {
      setBusy(null);
    }
  }

  async function handleSaveProxy(override) {
    const value = (typeof override === 'string' ? override : proxyValue).trim();
    setProxyBusy(true);
    setProxyFeedback(null);
    try {
      const result = await onSetProxy(account.id, value);
      if (result?.success) {
        setProxyOverride(value);
        setProxyValue(value);
        setProxyFeedback({
          tone: 'ok',
          text: value ? '代理已保存' : '已清除代理，切换为直连',
        });
      } else {
        setProxyFeedback({
          tone: 'err',
          text: `保存失败：${result?.error || '后端未返回原因。'}`,
        });
      }
    } catch (e) {
      setProxyFeedback({ tone: 'err', text: `保存失败：${errorMessage(e)}` });
    } finally {
      setProxyBusy(false);
    }
  }

  function toggleProxyEditor() {
    if (!proxyOpen) {
      setProxyValue(proxyUrl);
      setProxyFeedback(null);
    }
    setProxyOpen((v) => !v);
  }

  async function handleToggle(enable) {
    setBusy('toggle');
    setConfirm(null);
    try {
      await onSetEnabled(account.id, enable);
      report(
        'ok',
        enable ? '账号已启用' : '账号已禁用',
        enable ? '账号已重新加入轮询。' : '账号不再接收新请求，需要手动启用。'
      );
    } catch (e) {
      report(
        'err',
        `${enable ? '启用' : '禁用'}失败：${errorMessage(e)}`,
        '请确认后端版本支持启停接口，然后刷新列表重试。'
      );
    } finally {
      setBusy(null);
    }
  }

  async function handleDelete() {
    setBusy('delete');
    try {
      await onDelete(account.id);
    } catch (e) {
      setBusy(null);
      setConfirm(null);
      report('err', `删除失败：${errorMessage(e)}`, '请刷新列表确认账号是否仍然存在，然后重试。');
    }
  }

  const anyBusy = busy !== null;
  const canDisable = account.status !== 'disabled';

  return (
    <article className="card account-card" aria-label={`账号 ${maskEmail(account.email)}`}>
      <div className="account-head">
        <div className="account-identity">
          <h3 className="account-email" title={account.email || undefined}>
            {maskEmail(account.email)}
          </h3>
          <p className="account-meta">
            <span>权重 {formatNumber(account.weight, Number.isInteger(Number(account.weight)) ? 0 : 1)}</span>
            <span className="sep" aria-hidden="true">·</span>
            <span>
              {validDate(account.expires_at)
                ? `${formatDate(account.expires_at)} 过期`
                : '有效期未知'}
            </span>
            {Number(account.active_requests) > 0 ? (
              <>
                <span className="sep" aria-hidden="true">·</span>
                <span className="chip">进行中 {formatNumber(account.active_requests)}</span>
              </>
            ) : null}
            {account.status === 'cooling' ? (
              <>
                <span className="sep" aria-hidden="true">·</span>
                <span>冷却结束后自动恢复</span>
              </>
            ) : null}
          </p>
        </div>

        <div className="account-badges">
          <span
            className={`badge ${proxyUrl ? 'badge-accent' : 'badge-neutral'}`}
            title={proxyUrl || '未配置代理，使用直连'}
          >
            <Icon name="globe" size={12} strokeWidth={2.2} />
            {proxyUrl ? `代理 ${proxyLabel}` : '直连'}
          </span>
          <span className={`badge badge-${status.cls}`}>
            <Icon name={status.icon} size={12} strokeWidth={2.4} />
            {status.label}
          </span>
        </div>
      </div>

      <dl className="account-metrics">
        <div className="metric">
          <dt>成功率</dt>
          <dd className="metric-value">{successLabel}</dd>
        </div>
        <div className="metric">
          <dt>总请求</dt>
          <dd className="metric-value">{formatNumber(account.total_requests)}</dd>
        </div>
        <div className="metric">
          <dt>平均延迟</dt>
          <dd className="metric-value">
            {latency > 0 ? (
              <>
                {Math.round(latency)}
                <span className="unit">ms</span>
              </>
            ) : (
              '—'
            )}
          </dd>
        </div>
        <div className="metric">
          <dt>重试次数</dt>
          <dd className="metric-value">{formatNumber(account.retries)}</dd>
        </div>
        <div className="metric">
          <dt>连续失败</dt>
          <dd className={`metric-value${failStreak >= 6 ? ' bad' : failStreak >= 3 ? ' warn' : ''}`}>
            {formatNumber(failStreak)}
            <span className="unit">次</span>
          </dd>
        </div>
        <div className="metric">
          <dt>总失败</dt>
          <dd className="metric-value">{formatNumber(account.total_fails)}</dd>
        </div>
      </dl>

      {quota && quotaLimit > 0 ? (
        <div className="quota">
          <div className="quota-head">
            <span>额度</span>
            <span className="quota-value">
              {formatNumber(quotaUsed)} / {formatNumber(quotaLimit)} {quotaUnit}
            </span>
          </div>
          <div
            className="progress"
            data-tone={quotaTone}
            role="progressbar"
            aria-label="额度使用进度"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(quotaPct)}
            aria-valuetext={`已用 ${formatNumber(quotaUsed)} / ${formatNumber(quotaLimit)} ${quotaUnit}`}
          >
            <span style={{ width: `${quotaPct}%` }} />
          </div>
          <div className="quota-foot">
            <span>已用 {Math.round(quotaPct)}%</span>
            <span>
              {validDate(quota.reset_at)
                ? `重置于 ${formatDate(quota.reset_at)}`
                : '未提供重置日期'}
            </span>
          </div>
        </div>
      ) : quota ? (
        <div className="quota">
          <div className="quota-head">
            <span>额度</span>
            <span className="quota-value">
              已用 {formatNumber(quotaUsed)} {quotaUnit}
            </span>
          </div>
          <p className="quota-foot">
            {validDate(quota.reset_at) ? `重置于 ${formatDate(quota.reset_at)} · ` : ''}
            上游未提供总额度
          </p>
        </div>
      ) : (
        <div className="quota">
          <div className="quota-head">
            <span>额度</span>
            <span className="quota-value">—</span>
          </div>
          <p className="quota-foot">上游未返回额度信息</p>
        </div>
      )}

      {proxyOpen ? (
        <div className="proxy-editor" id={`proxy-editor-${account.id}`}>
          <div className="proxy-editor-head">
            <div>
              <div className="setting-label">代理地址</div>
              <p className="field-hint">
                支持 http://、https://、socks5://、socks5h://；留空保存即恢复直连。
              </p>
            </div>
            <span className="chip">当前：{proxyLabel}</span>
          </div>
          <div className="input-with-action">
            <input
              className="input font-mono"
              value={proxyValue}
              onChange={(e) => {
                setProxyValue(e.target.value);
                setProxyFeedback(null);
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  handleSaveProxy();
                }
              }}
              autoComplete="off"
              spellCheck={false}
              placeholder="http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
              aria-label={`账号 ${maskEmail(account.email)} 的代理地址`}
              aria-describedby={`proxy-hint-${account.id}`}
            />
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={() => handleSaveProxy()}
              disabled={proxyBusy}
              aria-busy={proxyBusy}
            >
              {proxyBusy ? <span className="spinner" /> : <Icon name="check" size={13} />}
              保存
            </button>
            {proxyUrl ? (
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => handleSaveProxy('')}
                disabled={proxyBusy}
              >
                清空直连
              </button>
            ) : null}
          </div>
          <p className="field-hint" id={`proxy-hint-${account.id}`}>
            保存后立即对该账号的后续请求生效；协议或主机不合法时会在下方显示后端错误。
          </p>
          {proxyFeedback ? (
            <div
              className={`feedback feedback-${proxyFeedback.tone}`}
              role={proxyFeedback.tone === 'err' ? 'alert' : 'status'}
            >
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                <Icon
                  name={proxyFeedback.tone === 'ok' ? 'check' : 'alert'}
                  size={14}
                  strokeWidth={2.2}
                />
                {proxyFeedback.text}
              </span>
            </div>
          ) : null}
        </div>
      ) : null}

      {account.last_error ? (
        <p className="account-error">
          <Icon name="alert" size={14} />
          <span>最近错误：{account.last_error}</span>
        </p>
      ) : null}

      <div className="account-actions-foot">
        <div className="account-actions">
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={handleTest}
            disabled={anyBusy}
            aria-busy={busy === 'test'}
          >
            {busy === 'test' ? <span className="spinner" /> : <Icon name="play" size={13} />}
            测试
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={handleRefresh}
            disabled={anyBusy}
            aria-busy={busy === 'refresh'}
          >
            {busy === 'refresh' ? <span className="spinner" /> : <Icon name="refresh" size={13} />}
            刷新令牌
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={handleQuota}
            disabled={anyBusy}
            aria-busy={busy === 'quota'}
          >
            {busy === 'quota' ? <span className="spinner" /> : <Icon name="refresh" size={13} />}
            刷新额度
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={() => setDiagnoseOpen(true)}
            disabled={anyBusy}
          >
            <Icon name="activity" size={13} />
            诊断
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={toggleProxyEditor}
            aria-expanded={proxyOpen}
            aria-controls={`proxy-editor-${account.id}`}
            disabled={anyBusy}
          >
            <Icon name="globe" size={13} />
            代理
          </button>
          {canDisable ? (
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => {
                setFeedback(null);
                setConfirm('disable');
              }}
              disabled={anyBusy}
            >
              <Icon name="pause" size={13} />
              禁用
            </button>
          ) : (
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => handleToggle(true)}
              disabled={anyBusy}
              aria-busy={busy === 'toggle'}
            >
              {busy === 'toggle' ? <span className="spinner" /> : <Icon name="power" size={13} />}
              启用
            </button>
          )}
          <button
            type="button"
            className="btn btn-danger btn-sm push"
            onClick={() => {
              setFeedback(null);
              setConfirm('delete');
            }}
            disabled={anyBusy}
          >
            <Icon name="trash" size={13} />
            删除
          </button>
        </div>

        {confirm ? (
          <div className="inline-confirm" role="group" aria-label="确认操作">
            <span className="inline-confirm-msg">
              {confirm === 'delete'
                ? '删除后无法恢复，该账号的历史统计会一并移除。'
                : '禁用后账号不再接收新请求，需要手动启用才能恢复。'}
            </span>
            <div className="inline-confirm-actions">
              <button
                type="button"
                className="btn btn-sm btn-danger-solid"
                onClick={confirm === 'delete' ? handleDelete : () => handleToggle(false)}
                disabled={anyBusy}
                aria-busy={busy === 'delete' || busy === 'toggle'}
              >
                {busy === 'delete' || busy === 'toggle' ? <span className="spinner" /> : null}
                {confirm === 'delete' ? '确认删除' : '确认禁用'}
              </button>
              <button
                type="button"
                className="btn btn-sm btn-secondary"
                onClick={() => setConfirm(null)}
                disabled={anyBusy}
              >
                取消
              </button>
            </div>
          </div>
        ) : null}

        {feedback ? (
          <div
            className={`feedback feedback-${feedback.tone}`}
            role={feedback.tone === 'err' ? 'alert' : 'status'}
          >
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Icon name={feedback.tone === 'ok' ? 'check' : 'alert'} size={14} strokeWidth={2.2} />
              {feedback.text}
            </span>
            {feedback.hint ? <span className="feedback-hint">{feedback.hint}</span> : null}
          </div>
        ) : null}
      </div>

      {diagnoseOpen ? (
        <DiagnoseModal
          account={account}
          onDiagnose={onDiagnose}
          onClose={() => setDiagnoseOpen(false)}
        />
      ) : null}
    </article>
  );
}
