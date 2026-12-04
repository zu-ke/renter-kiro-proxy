import { useCallback, useEffect, useRef, useState } from 'react';
import { Modal } from './Modal.jsx';
import { Icon } from './Icons.jsx';
import { errorMessage } from '../lib/api.js';
import { maskEmail } from '../lib/format.js';

const STEP_PLACEHOLDERS = [0, 1, 2, 3, 4];

function formatMs(value) {
  const ms = Number(value);
  return `${Number.isFinite(ms) && ms >= 0 ? Math.round(ms) : 0} ms`;
}

/**
 * 单账号诊断结果：打开即调用 POST /api/accounts/:id/diagnose。
 * 顶部给出总体结论，下方逐项展示步骤、结果与耗时。
 */
export function DiagnoseModal({ account, onDiagnose, onClose }) {
  const [loading, setLoading] = useState(true);
  const [result, setResult] = useState(null);
  const [error, setError] = useState('');
  const seqRef = useRef(0);
  const aliveRef = useRef(true);

  const runDiagnose = useCallback(async () => {
    const seq = ++seqRef.current;
    setLoading(true);
    setError('');
    setResult(null);
    try {
      const data = await onDiagnose(account.id);
      if (!aliveRef.current || seq !== seqRef.current) return;
      if (data?.success) {
        setResult(data);
      } else {
        setError(data?.error || '诊断失败，后端未返回原因。');
      }
    } catch (e) {
      if (!aliveRef.current || seq !== seqRef.current) return;
      setError(errorMessage(e));
    } finally {
      if (aliveRef.current && seq === seqRef.current) setLoading(false);
    }
  }, [account.id, onDiagnose]);

  useEffect(() => {
    aliveRef.current = true;
    runDiagnose();
    return () => {
      aliveRef.current = false;
      seqRef.current += 1;
    };
  }, [runDiagnose]);

  const steps = Array.isArray(result?.steps) ? result.steps : [];
  const failed = steps.filter((step) => !step.ok).length;

  return (
    <Modal
      title="诊断结果"
      subtitle={`账号 ${maskEmail(account.email)} · 依次检查令牌、网络/代理、模型目录、额度与对话请求`}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="btn btn-secondary" onClick={onClose}>
            关闭
          </button>
          <button
            type="button"
            className="btn btn-primary"
            onClick={runDiagnose}
            disabled={loading}
            aria-busy={loading}
          >
            {loading ? <span className="spinner" /> : <Icon name="activity" size={14} />}
            {loading ? '正在诊断…' : '重新诊断'}
          </button>
        </>
      }
    >
      {loading ? (
        <div className="diag-loading" role="status" aria-live="polite">
          <p>
            <span className="spinner" />
            正在执行诊断，请稍候…
          </p>
          {STEP_PLACEHOLDERS.map((i) => (
            <div key={i} className="skeleton" style={{ height: 42 }} />
          ))}
        </div>
      ) : error ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>诊断失败：{error}</span>
        </div>
      ) : result ? (
        <>
          <div
            className={`result-strip ${result.ok ? 'result-strip-ok' : 'result-strip-err'}`}
            role="status"
          >
            <Icon name={result.ok ? 'check' : 'alert'} size={15} />
            <span>
              {result.ok
                ? `诊断通过：全部 ${steps.length} 项检查正常，账号可以正常使用。`
                : `诊断未通过：${failed} / ${steps.length} 项检查失败，请根据下方详情排查。`}
            </span>
          </div>

          <ol className="diag-steps">
            {steps.map((step, index) => (
              <li className="diag-step" key={`${step.name}-${index}`}>
                <span className={`diag-step-status ${step.ok ? 'is-ok' : 'is-err'}`}>
                  <Icon name={step.ok ? 'check' : 'x'} size={14} strokeWidth={2.4} />
                  {step.ok ? '通过' : '失败'}
                </span>
                <div className="diag-step-main">
                  <span className="diag-step-name">{step.name}</span>
                  <span className="diag-step-detail">{step.detail || '—'}</span>
                </div>
                <span className="diag-step-ms">{formatMs(step.ms)}</span>
              </li>
            ))}
          </ol>
        </>
      ) : null}
    </Modal>
  );
}
