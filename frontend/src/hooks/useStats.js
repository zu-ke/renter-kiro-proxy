import { useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest, errorMessage } from '../lib/api.js';

const POLL_INTERVAL = 2000;

/**
 * 轮询 /api/stats，保留上一轮数据用于“较上次”趋势。
 * 页面不可见时暂停轮询，回到前台立即补一次。
 */
export function useStats(apiKey) {
  const [stats, setStats] = useState(null);
  const [prevStats, setPrevStats] = useState(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const timerRef = useRef(null);
  const aliveRef = useRef(true);

  const fetchStats = useCallback(async () => {
    if (!apiKey) return;
    try {
      const data = await apiRequest('/api/stats', { apiKey });
      if (!aliveRef.current) return;
      setStats((prev) => {
        setPrevStats(prev);
        return data || null;
      });
      setError(null);
    } catch (e) {
      if (!aliveRef.current) return;
      setError(errorMessage(e));
    } finally {
      if (aliveRef.current) setLoading(false);
    }
  }, [apiKey]);

  useEffect(() => {
    aliveRef.current = true;
    if (!apiKey) return;

    fetchStats();

    const start = () => {
      if (timerRef.current) return;
      timerRef.current = setInterval(fetchStats, POLL_INTERVAL);
    };
    const stop = () => {
      if (!timerRef.current) return;
      clearInterval(timerRef.current);
      timerRef.current = null;
    };
    const onVisibility = () => {
      if (document.hidden) {
        stop();
      } else {
        fetchStats();
        start();
      }
    };

    start();
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      aliveRef.current = false;
      stop();
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [fetchStats, apiKey]);

  return { stats, prevStats, loading, error, refetch: fetchStats };
}
