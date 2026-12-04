import { useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';
import { apiRequest, errorMessage } from '../lib/api.js';
import { copyText } from '../lib/clipboard.js';

const THEME_OPTIONS = [
  { id: 'light', label: '浅色', icon: 'sun' },
  { id: 'dark', label: '深色', icon: 'moon' },
  { id: 'system', label: '跟随系统', icon: 'monitor' },
];

function settingsToForm(settings) {
  return {
    max_retries: String(settings?.max_retries ?? 3),
    cooldown_minutes: String(settings?.cooldown_minutes ?? 5),
    disable_after_fails: String(settings?.disable_after_fails ?? 6),
  };
}

function validateScheduler(form) {
  const errors = {};
  const retries = Number(form.max_retries);
  if (
    form.max_retries.trim() === '' ||
    !Number.isInteger(retries) ||
    retries < 1 ||
    retries > 10
  ) {
    errors.max_retries = '请输入 1–10 之间的整数。';
  }
  const cooldown = Number(form.cooldown_minutes);
  if (
    form.cooldown_minutes.trim() === '' ||
    !Number.isInteger(cooldown) ||
    cooldown < 1 ||
    cooldown > 1440
  ) {
    errors.cooldown_minutes = '请输入 1–1440 之间的整数（分钟）。';
  }
  const fails = Number(form.disable_after_fails);
  if (
    form.disable_after_fails.trim() === '' ||
    !Number.isInteger(fails) ||
    fails < 0 ||
    fails > 100
  ) {
    errors.disable_after_fails = '请输入 0–100 之间的整数，0 表示不自动禁用。';
  }
  return errors;
}

function describeSettings(settings) {
  if (!settings) return '';
  const disable = Number(settings.disable_after_fails);
  return `当前生效：重试 ${settings.max_retries} 次 · 冷却 ${settings.cooldown_minutes} 分钟 · ${
    disable > 0 ? `连续失败 ${disable} 次自动禁用` : '不自动禁用'
  }`;
}

function maskKey(key) {
  if (!key) return '—';
  if (key.length <= 10) return '••••••••';
  return `${key.slice(0, 4)}••••••••••••${key.slice(-4)}`;
}

export function Settings({ apiKey, onLogout, themeMode, theme, onThemeModeChange }) {
  const [showKey, setShowKey] = useState(false);
  const [copied, setCopied] = useState('');
  const timerRef = useRef(null);

  const [scheduler, setScheduler] = useState(null);
  const [schedulerForm, setSchedulerForm] = useState(() => settingsToForm(null));
  const [schedulerLoading, setSchedulerLoading] = useState(true);
  const [schedulerSaving, setSchedulerSaving] = useState(false);
  const [schedulerError, setSchedulerError] = useState('');
  const [schedulerNotice, setSchedulerNotice] = useState('');
  const [schedulerFieldErrors, setSchedulerFieldErrors] = useState({});

  const baseUrl =
    typeof window !== 'undefined' && window.location.origin.startsWith('http')
      ? window.location.origin
      : 'http://localhost:3000';

  const sdkExample = `import Anthropic from "@anthropic-ai/sdk";

const client = new Anthropic({
  baseURL: "${baseUrl}",
  apiKey: "YOUR_PROXY_API_KEY",
});`;

  const envExample = `export ANTHROPIC_BASE_URL="${baseUrl}"
export ANTHROPIC_API_KEY="YOUR_PROXY_API_KEY"`;

  useEffect(
    () => () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    },
    []
  );

  useEffect(() => {
    if (!apiKey) {
      setSchedulerLoading(false);
      return undefined;
    }
    let alive = true;
    setSchedulerLoading(true);
    apiRequest('/api/settings', { apiKey })
      .then((data) => {
        if (!alive || !data) return;
        setScheduler(data);
        setSchedulerForm(settingsToForm(data));
        setSchedulerError('');
      })
      .catch((e) => {
        if (alive) setSchedulerError(`调度设置加载失败：${errorMessage(e)}`);
      })
      .finally(() => {
        if (alive) setSchedulerLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [apiKey]);

  function updateSchedulerField(key, value) {
    setSchedulerForm((prev) => ({ ...prev, [key]: value }));
    setSchedulerFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
    setSchedulerNotice('');
  }

  async function handleSaveScheduler() {
    const errors = validateScheduler(schedulerForm);
    setSchedulerFieldErrors(errors);
    setSchedulerError('');
    setSchedulerNotice('');
    if (Object.keys(errors).length > 0) return;

    setSchedulerSaving(true);
    try {
      const payload = {
        max_retries: Number(schedulerForm.max_retries),
        cooldown_minutes: Number(schedulerForm.cooldown_minutes),
        disable_after_fails: Number(schedulerForm.disable_after_fails),
      };
      const result = await apiRequest('/api/settings', {
        apiKey,
        method: 'PUT',
        body: payload,
      });
      if (result && result.success === false) {
        setSchedulerError(`保存失败：${result.error || '后端未返回原因。'}`);
      } else {
        const effective = result?.settings || payload;
        setScheduler(effective);
        setSchedulerForm(settingsToForm(effective));
        setSchedulerNotice(`调度设置已保存并生效。${describeSettings(effective)}`);
      }
    } catch (e) {
      setSchedulerError(`保存失败：${errorMessage(e)}`);
    } finally {
      setSchedulerSaving(false);
    }
  }

  async function handleCopy(value, tag) {
    const ok = await copyText(value);
    if (!ok) {
      setCopied('failed');
      return;
    }
    setCopied(tag);
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopied(''), 1800);
  }

  return (
    <>
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">设置</h1>
          <p className="page-sub">外观、调度、身份认证与接入方式</p>
        </div>
      </header>

      <div className="settings-stack">
        <section className="card card-pad" aria-labelledby="settings-theme">
          <h2 className="card-section-title" id="settings-theme">
            外观
          </h2>
          <p className="card-sub" style={{ marginBottom: 12 }}>
            默认跟随系统外观；选择会保存在本机（kiro_theme）。
          </p>
          <div className="setting-row">
            <div>
              <div className="setting-label">主题</div>
              <div className="setting-desc">
                当前显示为{theme === 'dark' ? '深色' : '浅色'}。深色模式使用更柔和的表面色，正文保持足够对比度。
              </div>
            </div>
            <div className="segmented" role="group" aria-label="选择主题">
              {THEME_OPTIONS.map((option) => (
                <button
                  key={option.id}
                  type="button"
                  aria-pressed={themeMode === option.id}
                  onClick={() => onThemeModeChange(option.id)}
                >
                  {option.label}
                </button>
              ))}
            </div>
          </div>
        </section>

        <section className="card card-pad" aria-labelledby="settings-scheduler">
          <h2 className="card-section-title" id="settings-scheduler">
            调度设置
          </h2>
          <p className="card-sub" style={{ marginBottom: 4 }}>
            控制账号失败后的重试、冷却与自动禁用；保存后立即对后续请求生效。
          </p>

          {schedulerLoading ? (
            <div className="scheduler-loading" role="status">
              <p>
                <span className="spinner" />
                正在加载调度设置…
              </p>
              <div className="skeleton" style={{ height: 74 }} />
            </div>
          ) : (
            <>
              {schedulerError ? (
                <div className="result-strip result-strip-err" role="alert" style={{ marginTop: 10 }}>
                  <Icon name="alert" size={15} />
                  <span>{schedulerError}</span>
                </div>
              ) : null}

              <div className="scheduler-grid">
                <div className="field">
                  <label className="field-label" htmlFor="sched-retries">
                    请求重试次数
                  </label>
                  <input
                    id="sched-retries"
                    className="input"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    max={10}
                    step={1}
                    value={schedulerForm.max_retries}
                    onChange={(e) => updateSchedulerField('max_retries', e.target.value)}
                    aria-invalid={schedulerFieldErrors.max_retries ? 'true' : undefined}
                    aria-describedby={`sched-retries-hint${
                      schedulerFieldErrors.max_retries ? ' sched-retries-error' : ''
                    }`}
                  />
                  <p className="field-hint" id="sched-retries-hint">
                    单个请求失败后最多重试的次数，范围 1–10。
                  </p>
                  {schedulerFieldErrors.max_retries ? (
                    <p className="field-error" id="sched-retries-error" role="alert">
                      {schedulerFieldErrors.max_retries}
                    </p>
                  ) : null}
                </div>

                <div className="field">
                  <label className="field-label" htmlFor="sched-cooldown">
                    冷却时长（分钟）
                  </label>
                  <input
                    id="sched-cooldown"
                    className="input"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    max={1440}
                    step={1}
                    value={schedulerForm.cooldown_minutes}
                    onChange={(e) => updateSchedulerField('cooldown_minutes', e.target.value)}
                    aria-invalid={schedulerFieldErrors.cooldown_minutes ? 'true' : undefined}
                    aria-describedby={`sched-cooldown-hint${
                      schedulerFieldErrors.cooldown_minutes ? ' sched-cooldown-error' : ''
                    }`}
                  />
                  <p className="field-hint" id="sched-cooldown-hint">
                    账号进入冷却后的等待时长，范围 1–1440。
                  </p>
                  {schedulerFieldErrors.cooldown_minutes ? (
                    <p className="field-error" id="sched-cooldown-error" role="alert">
                      {schedulerFieldErrors.cooldown_minutes}
                    </p>
                  ) : null}
                </div>

                <div className="field">
                  <label className="field-label" htmlFor="sched-disable">
                    自动禁用阈值（连续失败）
                  </label>
                  <input
                    id="sched-disable"
                    className="input"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={100}
                    step={1}
                    value={schedulerForm.disable_after_fails}
                    onChange={(e) => updateSchedulerField('disable_after_fails', e.target.value)}
                    aria-invalid={schedulerFieldErrors.disable_after_fails ? 'true' : undefined}
                    aria-describedby={`sched-disable-hint${
                      schedulerFieldErrors.disable_after_fails ? ' sched-disable-error' : ''
                    }`}
                  />
                  <p className="field-hint" id="sched-disable-hint">
                    连续失败达到该次数后自动禁用，范围 0–100；0 表示不自动禁用。
                  </p>
                  {schedulerFieldErrors.disable_after_fails ? (
                    <p className="field-error" id="sched-disable-error" role="alert">
                      {schedulerFieldErrors.disable_after_fails}
                    </p>
                  ) : null}
                </div>
              </div>

              <div className="scheduler-notes">
                <p className="field-hint">说明：</p>
                <ul className="notice-list">
                  <li>连续失败 3 次后触发冷却；冷却结束自动恢复，期间不接收新请求。</li>
                  <li>连续失败达到阈值后账号会被自动禁用，需要手动启用才能恢复。</li>
                  <li>400/404/422 属于请求错误，不计入账号失败，也不会触发冷却或禁用。</li>
                </ul>
              </div>

              <div className="scheduler-foot">
                <span className="scheduler-effective">{describeSettings(scheduler)}</span>
                <button
                  type="button"
                  className="btn btn-primary"
                  onClick={handleSaveScheduler}
                  disabled={schedulerSaving}
                  aria-busy={schedulerSaving}
                >
                  {schedulerSaving ? <span className="spinner" /> : <Icon name="check" size={14} />}
                  {schedulerSaving ? '正在保存…' : '保存调度设置'}
                </button>
              </div>

              {schedulerNotice ? (
                <div className="result-strip result-strip-ok" role="status" style={{ marginTop: 10 }}>
                  <Icon name="check" size={15} />
                  <span>{schedulerNotice}</span>
                </div>
              ) : null}
            </>
          )}
        </section>

        <section className="card card-pad" aria-labelledby="settings-auth">
          <h2 className="card-section-title" id="settings-auth">
            身份认证
          </h2>
          <p className="card-sub" style={{ marginBottom: 12 }}>
            当前会话使用登录时输入的密钥，保存在本机浏览器。
          </p>

          <div className="setting-row">
            <div style={{ flex: '1 1 320px', minWidth: 0 }}>
              <label className="setting-label" htmlFor="current-key">
                PROXY_API_KEY
              </label>
              <div className="input-with-action" style={{ marginTop: 6 }}>
                <input
                  id="current-key"
                  className="input font-mono"
                  value={showKey ? apiKey : maskKey(apiKey)}
                  readOnly
                />
                <button
                  type="button"
                  className="btn btn-secondary btn-icon"
                  onClick={() => setShowKey((v) => !v)}
                  aria-label={showKey ? '隐藏当前密钥' : '显示当前密钥'}
                  title={showKey ? '隐藏' : '显示'}
                >
                  <Icon name={showKey ? 'eyeOff' : 'eye'} size={16} />
                </button>
                <button
                  type="button"
                  className="btn btn-secondary btn-icon"
                  onClick={() => handleCopy(apiKey, 'key')}
                  aria-label="复制当前 API 密钥"
                  title="复制"
                >
                  <Icon name={copied === 'key' ? 'check' : 'copy'} size={16} />
                </button>
              </div>
              <p className="field-hint" style={{ marginTop: 6 }}>
                如需更换密钥，请先退出登录，再用新密钥登录。
              </p>
            </div>
          </div>

          <div className="setting-row">
            <div>
              <div className="setting-label">退出登录</div>
              <div className="setting-desc">
                清除本机保存的密钥并返回登录页。账号与统计数据不会受到影响。
              </div>
            </div>
            <button type="button" className="btn btn-danger btn-sm" onClick={onLogout}>
              <Icon name="logout" size={14} />
              退出登录
            </button>
          </div>
        </section>

        <section className="card card-pad" aria-labelledby="settings-endpoint">
          <h2 className="card-section-title" id="settings-endpoint">
            代理地址
          </h2>
          <p className="card-sub" style={{ marginBottom: 12 }}>
            将客户端或 SDK 的 Base URL 指向下面的地址即可接入。
          </p>

          <div className="field">
            <label className="field-label" htmlFor="base-url">
              基础地址
            </label>
            <div className="url-row">
              <input id="base-url" className="input font-mono" value={baseUrl} readOnly />
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => handleCopy(baseUrl, 'url')}
              >
                <Icon name={copied === 'url' ? 'check' : 'copy'} size={14} />
                {copied === 'url' ? '已复制' : '复制'}
              </button>
            </div>
            <p className="field-hint">
              接口前缀为 <span className="mono">/v1</span>，Anthropic SDK 会自动拼接。
            </p>
          </div>

          <div className="code-wrap" style={{ marginTop: 16 }}>
            <div className="code-head">
              <span>SDK 示例</span>
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                onClick={() => handleCopy(sdkExample, 'sdk')}
              >
                <Icon name={copied === 'sdk' ? 'check' : 'copy'} size={13} />
                {copied === 'sdk' ? '已复制' : '复制代码'}
              </button>
            </div>
            <pre className="code-block">{sdkExample}</pre>
          </div>

          <div className="code-wrap" style={{ marginTop: 12 }}>
            <div className="code-head">
              <span>环境变量</span>
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                onClick={() => handleCopy(envExample, 'env')}
              >
                <Icon name={copied === 'env' ? 'check' : 'copy'} size={13} />
                {copied === 'env' ? '已复制' : '复制'}
              </button>
            </div>
            <pre className="code-block">{envExample}</pre>
          </div>
        </section>

        <span className="visually-hidden" role="status">
          {copied === 'failed' ? '复制失败，请手动选中文本后复制' : copied ? '已复制到剪贴板' : ''}
        </span>
      </div>
    </>
  );
}
