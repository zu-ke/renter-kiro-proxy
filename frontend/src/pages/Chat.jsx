import { useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../components/Icons.jsx';

const FALLBACK_MODELS = ['claude-sonnet-4-6', 'claude-opus-4-7', 'claude-haiku-4-5'];

const SUGGESTIONS = [
  '用一句话介绍你自己',
  '解释一下什么是 API 网关',
  '写一个 JavaScript 防抖函数',
];

export function Chat({ apiKey }) {
  const [models, setModels] = useState(FALLBACK_MODELS);
  const [model, setModel] = useState(FALLBACK_MODELS[0]);
  const [messages, setMessages] = useState([]);
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  const abortRef = useRef(null);
  const streamRef = useRef(null);
  const inputRef = useRef(null);

  useEffect(() => {
    if (!apiKey) return undefined;
    let cancelled = false;
    fetch('/v1/models', { headers: { 'x-api-key': apiKey } })
      .then((r) => (r.ok ? r.json() : null))
      .then((d) => {
        if (cancelled) return;
        const ids = (d?.data || []).map((m) => m.id).filter(Boolean);
        if (ids.length) {
          setModels(ids);
          setModel((prev) => (ids.includes(prev) ? prev : ids[0]));
        }
      })
      .catch(() => {
        /* 模型列表不可用时保留内置候选，发送时仍会给出明确错误 */
      });
    return () => {
      cancelled = true;
    };
  }, [apiKey]);

  useEffect(() => {
    const el = streamRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages, sending]);

  const send = useCallback(async () => {
    const text = input.trim();
    if (!text || sending) return;

    setError('');
    setInput('');
    const history = [...messages, { role: 'user', content: text }];
    setMessages([...history, { role: 'assistant', content: '' }]);
    setSending(true);

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      const res = await fetch('/v1/messages', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'x-api-key': apiKey,
        },
        signal: controller.signal,
        body: JSON.stringify({
          model,
          max_tokens: 2048,
          stream: true,
          messages: history,
        }),
      });

      if (!res.ok) {
        const body = await res.text().catch(() => '');
        let msg = `HTTP ${res.status}`;
        try {
          msg = JSON.parse(body).error || msg;
        } catch {
          if (body) msg = body.slice(0, 300);
        }
        throw new Error(msg);
      }

      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';
      let acc = '';

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const events = buffer.split('\n\n');
        buffer = events.pop() || '';
        for (const evt of events) {
          const dataLines = evt.split('\n').filter((l) => l.startsWith('data:'));
          for (const line of dataLines) {
            const payload = line.slice(5).trim();
            if (!payload || payload === '[DONE]') continue;
            try {
              const j = JSON.parse(payload);
              if (j.type === 'content_block_delta' && j.delta?.text) {
                acc += j.delta.text;
                setMessages((prev) => {
                  const next = [...prev];
                  next[next.length - 1] = { role: 'assistant', content: acc };
                  return next;
                });
              }
            } catch {
              /* 忽略不完整的事件片段 */
            }
          }
        }
      }

      if (!acc) {
        throw new Error('代理返回了空响应（上游未返回内容）');
      }
    } catch (e) {
      if (e.name !== 'AbortError') {
        setError(
          `请求失败：${e.message || '未知错误'} 请检查所选模型是否可用，或稍后重试。`
        );
        setMessages((prev) => {
          const next = [...prev];
          if (
            next[next.length - 1]?.role === 'assistant' &&
            next[next.length - 1].content === ''
          ) {
            next.pop();
          }
          return next;
        });
      }
    } finally {
      setSending(false);
      abortRef.current = null;
    }
  }, [input, sending, messages, model, apiKey]);

  function stop() {
    abortRef.current?.abort();
  }

  function clear() {
    setMessages([]);
    setError('');
  }

  function useSuggestion(text) {
    setInput(text);
    inputRef.current?.focus();
  }

  function handleClear() {
    clear();
    inputRef.current?.focus();
  }

  return (
    <div className="chat-page">
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">测试对话</h1>
          <p className="page-sub">通过代理转发一条消息，验证账号池是否可以正常使用</p>
        </div>
        <div className="page-actions">
          <label className="visually-hidden" htmlFor="chat-model">
            选择模型
          </label>
          <select
            id="chat-model"
            className="select"
            value={model}
            onChange={(e) => setModel(e.target.value)}
            disabled={sending}
            style={{ width: 'auto', minWidth: 190, fontFamily: 'var(--font-mono)', fontSize: 13 }}
          >
            {models.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={handleClear}
            disabled={sending || messages.length === 0}
          >
            清空
          </button>
        </div>
      </header>

      {error ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>{error}</span>
        </div>
      ) : null}

      <div className="card chat-panel">
        <div
          className="chat-stream"
          ref={streamRef}
          role="log"
          aria-live="polite"
          aria-label="对话消息"
        >
          {messages.length === 0 && !sending ? (
            <div className="chat-empty">
              <span className="chat-empty-icon">
                <Icon name="chat" size={20} />
              </span>
              <p className="empty-title">开始一段测试对话</p>
              <p className="empty-text">
                消息会经过本代理，从账号池中选择可用账号转发到 Kiro 上游。
              </p>
              <div className="chat-suggestions">
                {SUGGESTIONS.map((text) => (
                  <button
                    key={text}
                    type="button"
                    className="chat-suggestion"
                    onClick={() => useSuggestion(text)}
                  >
                    {text}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            messages.map((m, i) => {
              const pending =
                sending && i === messages.length - 1 && m.role === 'assistant' && !m.content;
              return (
                <div key={i} className={`msg msg-${m.role}`}>
                  <span className="msg-role">{m.role === 'user' ? '你' : 'Kiro'}</span>
                  <div className="bubble">
                    {m.content ? (
                      m.content
                    ) : pending ? (
                      <span className="bubble-pending">正在生成…</span>
                    ) : null}
                  </div>
                </div>
              );
            })
          )}
        </div>

        <div className="chat-compose">
          <label className="visually-hidden" htmlFor="chat-input">
            输入消息
          </label>
          <textarea
            id="chat-input"
            ref={inputRef}
            className="textarea"
            placeholder="输入消息，Enter 发送，Shift+Enter 换行"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault();
                send();
              }
            }}
            rows={2}
          />
          {sending ? (
            <button type="button" className="btn btn-danger" onClick={stop}>
              <Icon name="stop" size={14} />
              停止
            </button>
          ) : (
            <button
              type="button"
              className="btn btn-primary"
              onClick={send}
              disabled={!input.trim()}
            >
              <Icon name="send" size={14} strokeWidth={2.2} />
              发送
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
