/* 同源请求封装：统一带 x-api-key，统一解析后端 { error } 响应。 */

export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

export async function apiRequest(path, { apiKey, method = 'GET', body, signal } = {}) {
  const headers = { 'x-api-key': apiKey || '' };
  const init = { method, headers, signal };

  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }

  let res;
  try {
    res = await fetch(path, init);
  } catch (e) {
    if (e.name === 'AbortError') throw e;
    throw new ApiError('无法连接到代理服务，请确认后端已启动且与面板同源。', 0);
  }

  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }

  if (!res.ok) {
    const raw =
      data &&
      (typeof data.error === 'string'
        ? data.error
        : data.error?.message || data.message);
    let message = raw || `HTTP ${res.status}`;
    if (res.status === 401 || res.status === 403) {
      message = '鉴权失败：API 密钥无效或已失效。';
    } else if (res.status === 404 && !raw) {
      message = '接口不存在（HTTP 404），请确认后端版本与面板一致。';
    }
    throw new ApiError(message, res.status);
  }

  return data;
}

export function errorMessage(e) {
  if (!e) return '未知错误';
  return e.message || String(e);
}
