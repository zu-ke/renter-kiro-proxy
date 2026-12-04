import { useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest, errorMessage } from '../lib/api.js';

/**
 * 账号池数据与操作。
 * - fetchAccounts({ silent })：silent 用于轮询/操作后刷新，不触发骨架屏
 * - addAccounts 返回后端 { added, skipped, errors }
 * - enable / disable 按后端契约调用 POST /api/accounts/:id/(enable|disable)
 */
export function useAccounts(apiKey, { poll = 0 } = {}) {
  const [accounts, setAccounts] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [updatedAt, setUpdatedAt] = useState(null);
  const aliveRef = useRef(true);

  const fetchAccounts = useCallback(
    async ({ silent = false } = {}) => {
      if (!apiKey) return;
      if (!silent) setLoading(true);
      try {
        const data = await apiRequest('/api/accounts', { apiKey });
        if (!aliveRef.current) return;
        setAccounts(Array.isArray(data?.accounts) ? data.accounts : []);
        setUpdatedAt(new Date());
        setError(null);
      } catch (e) {
        if (!aliveRef.current) return;
        setError(errorMessage(e));
      } finally {
        if (aliveRef.current) setLoading(false);
      }
    },
    [apiKey]
  );

  useEffect(() => {
    aliveRef.current = true;
    fetchAccounts();
    return () => {
      aliveRef.current = false;
    };
  }, [fetchAccounts]);

  useEffect(() => {
    if (!apiKey || !poll) return undefined;
    const timer = setInterval(() => {
      if (!document.hidden) fetchAccounts({ silent: true });
    }, poll);
    return () => clearInterval(timer);
  }, [apiKey, poll, fetchAccounts]);

  const addAccounts = useCallback(
    async (payload) => {
      const result = await apiRequest('/api/accounts', {
        apiKey,
        method: 'POST',
        body: payload,
      });
      await fetchAccounts({ silent: true });
      return result;
    },
    [apiKey, fetchAccounts]
  );

  const deleteAccount = useCallback(
    async (id) => {
      await apiRequest(`/api/accounts/${encodeURIComponent(id)}`, {
        apiKey,
        method: 'DELETE',
      });
      setAccounts((prev) => prev.filter((a) => a.id !== id));
    },
    [apiKey]
  );

  const testAccount = useCallback(
    async (id) => {
      return apiRequest(`/api/accounts/${encodeURIComponent(id)}/test`, {
        apiKey,
        method: 'POST',
      });
    },
    [apiKey]
  );

  const refreshAccount = useCallback(
    async (id) => {
      const result = await apiRequest(`/api/accounts/${encodeURIComponent(id)}/refresh`, {
        apiKey,
      });
      if (result?.success) await fetchAccounts({ silent: true });
      return result;
    },
    [apiKey, fetchAccounts]
  );

  const refreshQuota = useCallback(
    async (id) => {
      const result = await apiRequest(`/api/accounts/${encodeURIComponent(id)}/quota`, {
        apiKey,
        method: 'POST',
      });
      if (result?.success) await fetchAccounts({ silent: true });
      return result;
    },
    [apiKey, fetchAccounts]
  );

  const diagnoseAccount = useCallback(
    async (id) => {
      return apiRequest(`/api/accounts/${encodeURIComponent(id)}/diagnose`, {
        apiKey,
        method: 'POST',
      });
    },
    [apiKey]
  );

  const setProxy = useCallback(
    async (id, proxyUrl) => {
      const result = await apiRequest(`/api/accounts/${encodeURIComponent(id)}/proxy`, {
        apiKey,
        method: 'PUT',
        body: { proxy_url: proxyUrl },
      });
      if (result?.success) await fetchAccounts({ silent: true });
      return result;
    },
    [apiKey, fetchAccounts]
  );

  const setEnabled = useCallback(
    async (id, enabled) => {
      const action = enabled ? 'enable' : 'disable';
      const result = await apiRequest(`/api/accounts/${encodeURIComponent(id)}/${action}`, {
        apiKey,
        method: 'POST',
      });
      await fetchAccounts({ silent: true });
      return result;
    },
    [apiKey, fetchAccounts]
  );

  return {
    accounts,
    loading,
    error,
    updatedAt,
    fetchAccounts,
    addAccounts,
    deleteAccount,
    testAccount,
    refreshAccount,
    refreshQuota,
    diagnoseAccount,
    setProxy,
    setEnabled,
  };
}
