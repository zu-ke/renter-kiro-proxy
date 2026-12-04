import { useEffect, useId, useRef, useState } from 'react';
import { Icon } from './Icons.jsx';

function parseAccounts(raw) {
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch {
    throw new Error('JSON 格式不正确，无法解析。请检查引号、逗号和括号是否配对，或从账号工具重新导出文件。');
  }
  const list = Array.isArray(parsed) ? parsed : [parsed];
  if (list.length === 0) {
    throw new Error('文件里没有账号。请至少提供一个账号对象，例如 [{"email":"…"}]。');
  }
  if (list.some((item) => item === null || typeof item !== 'object' || Array.isArray(item))) {
    throw new Error('账号格式不正确。每一项都应该是对象，例如 {"email":"…","refresh_token":"…"}。');
  }
  return list;
}

export function FileUpload({ onData, label }) {
  const [text, setText] = useState('');
  const [error, setError] = useState('');
  const [dragging, setDragging] = useState(false);
  const [fileName, setFileName] = useState('');
  const inputRef = useRef(null);
  const errorRef = useRef(null);
  const textareaId = useId();

  useEffect(() => {
    if (error && errorRef.current) {
      errorRef.current.scrollIntoView({ block: 'nearest' });
    }
  }, [error]);

  function commit(raw, name = '') {
    setText(raw);
    setFileName(name);
    if (!raw.trim()) {
      setError('');
      onData(null);
      return;
    }
    try {
      const list = parseAccounts(raw);
      setError('');
      onData(list);
    } catch (e) {
      setError(e.message);
      onData(null);
    }
  }

  function handleFiles(files) {
    const file = files && files[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = (e) => commit(String(e.target?.result || ''), file.name);
    reader.onerror = () => {
      setError('文件读取失败。请确认文件没有损坏，或改用粘贴 JSON 的方式。');
      onData(null);
    };
    reader.readAsText(file);
  }

  function clear() {
    setText('');
    setFileName('');
    setError('');
    onData(null);
    if (inputRef.current) inputRef.current.value = '';
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <input
        ref={inputRef}
        type="file"
        accept=".json,application/json"
        className="visually-hidden"
        tabIndex={-1}
        onChange={(e) => handleFiles(e.target.files)}
        aria-hidden="true"
      />

      <button
        type="button"
        className="dropzone"
        data-dragging={dragging}
        onClick={() => inputRef.current?.click()}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          handleFiles(e.dataTransfer.files);
        }}
      >
        <span className="dropzone-icon">
          <Icon name="upload" size={16} />
        </span>
        <strong>{label || '拖入账号 JSON 文件'}</strong>
        <span>或点击选择文件 · 支持单个对象或对象数组</span>
        {fileName ? <span className="chip">{fileName}</span> : null}
      </button>

      <div className="field">
        <label className="field-label" htmlFor={textareaId}>
          或直接粘贴 JSON
        </label>
        <textarea
          id={textareaId}
          className="textarea font-mono"
          rows={5}
          placeholder='[{"email":"user@example.com","refresh_token":"…"}]'
          value={text}
          onChange={(e) => commit(e.target.value)}
          aria-describedby={error ? `${textareaId}-error` : undefined}
          spellCheck={false}
        />

        {error ? (
          <div
            className="result-strip result-strip-err"
            id={`${textareaId}-error`}
            role="alert"
            ref={errorRef}
          >
            <Icon name="alert" size={15} />
            <span>{error}</span>
          </div>
        ) : null}

        <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
          <span className="field-hint">粘贴后会自动校验并统计可导入数量。</span>
          {text ? (
            <button type="button" className="btn-link" onClick={clear}>
              清空内容
            </button>
          ) : null}
        </div>
      </div>
    </div>
  );
}
