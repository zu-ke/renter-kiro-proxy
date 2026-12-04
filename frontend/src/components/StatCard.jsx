import { Icon } from './Icons.jsx';

function formatValue(value) {
  if (value === null || value === undefined || value === '') return '—';
  if (typeof value === 'number') return value.toLocaleString('zh-CN');
  return value;
}

export function StatCard({
  label,
  value,
  unit,
  trend,
  trendSuffix = '',
  trendLabel = '较上次',
  hint,
  loading = false,
  icon,
}) {
  const hasTrend = trend !== null && trend !== undefined && Number.isFinite(trend);
  const trendClass =
    !hasTrend || trend === 0 ? 'trend-flat' : trend > 0 ? 'trend-up' : 'trend-down';
  const sign = hasTrend && trend > 0 ? '+' : '';

  return (
    <div className="card stat-card">
      <div className="stat-label">
        {icon ? <Icon name={icon} size={14} /> : null}
        {label}
      </div>

      {loading ? (
        <div className="skeleton" style={{ height: 32, width: '62%' }} />
      ) : (
        <div className="stat-value">
          {formatValue(value)}
          {unit ? <span className="stat-unit">{unit}</span> : null}
        </div>
      )}

      <div className="stat-foot" aria-live="polite">
        {!loading && hasTrend ? (
          <>
            <span className={`trend ${trendClass}`}>
              {trend === 0 ? (
                <Icon name="minus" size={12} strokeWidth={2.4} />
              ) : (
                <Icon name={trend > 0 ? 'arrowUp' : 'arrowDown'} size={12} strokeWidth={2.4} />
              )}
              {trend === 0 ? '持平' : `${sign}${trend}${trendSuffix}`}
            </span>
            <span>{trendLabel}</span>
          </>
        ) : null}
        {!loading && !hasTrend && hint ? <span>{hint}</span> : null}
        {loading ? <span className="visually-hidden">正在加载</span> : null}
      </div>
    </div>
  );
}
