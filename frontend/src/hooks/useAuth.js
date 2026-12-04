import { useCallback, useState } from 'react';

const STORAGE_KEY = 'kiro_proxy_api_key';

export function useAuth() {
  const [apiKey, setApiKey] = useState(() => {
    try {
      return localStorage.getItem(STORAGE_KEY) || '';
    } catch {
      return '';
    }
  });
  const [isAuthenticated, setIsAuthenticated] = useState(() => !!apiKey);

  const login = useCallback((key) => {
    const trimmed = key.trim();
    try {
      localStorage.setItem(STORAGE_KEY, trimmed);
    } catch {
      /* 隐私模式下写入失败时仍允许本次会话使用 */
    }
    setApiKey(trimmed);
    setIsAuthenticated(true);
  }, []);

  const logout = useCallback(() => {
    try {
      localStorage.removeItem(STORAGE_KEY);
    } catch {
      /* ignore */
    }
    setApiKey('');
    setIsAuthenticated(false);
  }, []);

  return { apiKey, isAuthenticated, login, logout };
}
