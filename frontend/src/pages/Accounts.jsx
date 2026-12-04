import { useEffect, useMemo, useState } from 'react';
import { AccountCard } from '../components/AccountCard.jsx';
import { FileUpload } from '../components/FileUpload.jsx';
import { Modal } from '../components/Modal.jsx';
import { Icon } from '../components/Icons.jsx';
import { useAccounts } from '../hooks/useAccounts.js';
import { apiRequest, errorMessage } from '../lib/api.js';

const STATUS_RANK = { active: 0, cooling: 1, disabled: 2 };

export function Accounts({ apiKey }) {
  const {
    accounts,
    loading,
    error,
    fetchAccounts,
    addAccounts,
    deleteAccount,
    testAccount,
    refreshAccount,
    refreshQuota,
    diagnoseAccount,
    setProxy,
    setEnabled,
  } = useAccounts(apiKey);

  const [scheduler, setScheduler] = useState(null);
  const [showAdd, setShowAdd] = useState(false);
  const [pending, setPending] = useState(null);
  const [adding, setAdding] = useState(false);
  const [addError, setAddError] = useState('');
  const [notice, setNotice] = useState(null);

  const sorted = useMemo(
    () =>
      [...accounts].sort(
        (a, b) => (STATUS_RANK[a.status] ?? 3) - (STATUS_RANK[b.status] ?? 3)
      ),
    [accounts]
  );

  const counts = accounts.reduce(
    (acc, account) => {
      if (account.status === 'cooling') acc.cooling += 1;
      else if (account.status === 'disabled') acc.disabled += 1;
      else acc.active += 1;
      return acc;
    },
    { active: 0, cooling: 0, disabled: 0 }
  );

  useEffect(() => {
    if (!apiKey) return undefined;
    let alive = true;
    apiRequest('/api/settings', { apiKey })
      .then((data) => {
        if (alive && data) setScheduler(data);
      })
      .catch(() => {
        /* 说明文字退回通用文案 */
      });
    return () => {
      alive = false;
    };
  }, [apiKey]);

  const cooldownMinutes = Number(scheduler?.cooldown_minutes);
  const disableAfterFails = Number(scheduler?.disable_after_fails);
  const hasScheduler = Number.isFinite(cooldownMinutes) && Number.isFinite(disableAfterFails);
  const ruleText = hasScheduler
    ? `连续失败 3 次进入冷却（${cooldownMinutes} 分钟）${
        disableAfterFails > 0
          ? `，连续失败 ${disableAfterFails} 次自动禁用`
          : '，不会自动禁用'
      }`
    : '连续失败 3 次进入冷却，达到自动禁用阈值后停用';

  function closeAdd() {
    if (adding) return;
    setShowAdd(false);
    setPending(null);
    setAddError('');
  }

  async function handleAdd() {
    if (!pending || pending.length === 0) return;
    setAdding(true);
    setAddError('');
    try {
      const result = await addAccounts(pending);
      const added = Number(result?.added) || 0;
      const skipped = Number(result?.skipped) || 0;
      const details = Array.isArray(result?.errors) ? result.errors : [];

      setShowAdd(false);
      setPending(null);

      if (added > 0) {
        setNotice({
          tone: 'ok',
          text: `导入完成：新增 ${added} 个账号${skipped ? `，跳过 ${skipped} 个重复或无效账号` : ''}。`,
          details: details.slice(0, 3),
        });
      } else {
        setNotice({
          tone: 'err',
          text: `没有导入任何账号${skipped ? `，跳过 ${skipped} 个` : ''}。`,
          details:
            details.length > 0
              ? details.slice(0, 3)
              : ['请检查账号 JSON 是否包含 email、refresh_token 等必填字段。'],
        });
      }
    } catch (e) {
      setAddError(
        `导入失败：${errorMessage(e)} 请检查 JSON 字段是否符合账号格式，或稍后重试。`
      );
    } finally {
      setAdding(false);
    }
  }

  return (
    <>
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">账号管理</h1>
          <p className="page-sub">
            共 {accounts.length} 个账号 · 活跃 {counts.active} · 冷却 {counts.cooling} · 禁用{' '}
            {counts.disabled}
          </p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-secondary btn-icon"
            onClick={() => fetchAccounts({ silent: true })}
            aria-label="刷新账号列表"
            title="刷新账号列表"
          >
            <Icon name="refresh" size={16} />
          </button>
          <button type="button" className="btn btn-primary" onClick={() => setShowAdd(true)}>
            <Icon name="plus" size={15} strokeWidth={2.2} />
            添加账号
          </button>
        </div>
      </header>

      <div className="notice">
        <Icon name="shield" size={16} />
        <p>
          <strong>自动保护规则：</strong>
          {ruleText}；禁用后需手动启用。冷却与禁用期间不接收新请求。阈值与冷却时长可在「设置 → 调度设置」中调整。
        </p>
      </div>

      {notice ? (
        <div
          className={`result-strip result-strip-${notice.tone === 'ok' ? 'ok' : 'err'}`}
          role={notice.tone === 'ok' ? 'status' : 'alert'}
        >
          <Icon name={notice.tone === 'ok' ? 'check' : 'alert'} size={15} />
          <div className="result-strip-body">
            <p>{notice.text}</p>
            {notice.details && notice.details.length > 0 ? (
              <ul className="notice-list">
                {notice.details.map((item, index) => (
                  <li key={index}>{item}</li>
                ))}
              </ul>
            ) : null}
          </div>
          <button
            type="button"
            className="result-strip-close"
            onClick={() => setNotice(null)}
            aria-label="关闭导入结果"
          >
            <Icon name="x" size={14} />
          </button>
        </div>
      ) : null}

      {error && accounts.length > 0 ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>账号列表刷新失败：{error} 当前展示的是上一次数据。</span>
        </div>
      ) : null}

      {loading && accounts.length === 0 ? (
        <div className="accounts-list" aria-busy="true">
          {[0, 1, 2].map((i) => (
            <div key={i} className="skeleton" style={{ height: 220 }} />
          ))}
        </div>
      ) : error && accounts.length === 0 ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="alert" size={20} />
          </span>
          <p className="empty-title">账号列表加载失败</p>
          <p className="empty-text">
            {error} 请检查后端服务与网络连接，然后重试。
          </p>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={() => fetchAccounts()}
          >
            重试
          </button>
        </div>
      ) : accounts.length === 0 ? (
        <div className="card empty">
          <span className="empty-icon">
            <Icon name="users" size={20} />
          </span>
          <p className="empty-title">还没有账号</p>
          <p className="empty-text">
            导入 kirocc 账号 JSON 后，账号会自动加入轮询并按权重分配请求。
          </p>
          <button type="button" className="btn btn-primary btn-sm" onClick={() => setShowAdd(true)}>
            添加账号
          </button>
        </div>
      ) : (
        <div className="accounts-list">
          {sorted.map((account) => (
            <AccountCard
              key={account.id}
              account={account}
              onTest={testAccount}
              onRefresh={refreshAccount}
              onQuota={refreshQuota}
              onDiagnose={diagnoseAccount}
              onSetProxy={setProxy}
              onDelete={deleteAccount}
              onSetEnabled={setEnabled}
            />
          ))}
        </div>
      )}

      {showAdd ? (
        <Modal
          title="添加账号"
          subtitle="支持拖入文件或粘贴 JSON；导入后自动参与轮询。"
          onClose={closeAdd}
          footer={
            <>
              <button
                type="button"
                className="btn btn-secondary"
                onClick={closeAdd}
                disabled={adding}
              >
                取消
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={handleAdd}
                disabled={!pending || pending.length === 0 || adding}
                aria-busy={adding}
              >
                {adding ? <span className="spinner" /> : null}
                {adding
                  ? '正在导入…'
                  : pending && pending.length > 0
                    ? `导入 ${pending.length} 个账号`
                    : '导入'}
              </button>
            </>
          }
        >
          <FileUpload onData={setPending} label="拖入 kirocc 账号 JSON 文件" />

          {addError ? (
            <div className="result-strip result-strip-err" role="alert" style={{ marginTop: 12 }}>
              <Icon name="alert" size={15} />
              <span>{addError}</span>
            </div>
          ) : null}

          <div style={{ marginTop: 10 }} aria-live="polite">
            {pending && pending.length > 0 ? (
              <p
                className="feedback feedback-ok"
                style={{ flexDirection: 'row', alignItems: 'center', gap: 6, margin: 0 }}
              >
                <Icon name="check" size={14} />
                已识别 {pending.length} 个账号，确认后开始导入。
              </p>
            ) : null}
          </div>
        </Modal>
      ) : null}
    </>
  );
}
