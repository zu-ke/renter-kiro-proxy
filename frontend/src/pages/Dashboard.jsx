import { StatCard } from '../components/StatCard.jsx';
import { Chart } from '../components/Chart.jsx';
import { Icon } from '../components/Icons.jsx';
import { useStats } from '../hooks/useStats.js';
import { useAccounts } from '../hooks/useAccounts.js';

function delta(current, previous) {
  if (current === null || current === undefined || previous === null || previous === undefined) {
    return null;
  }
  const value = Number(current) - Number(previous);
  return Number.isFinite(value) ? value : null;
}

export function Dashboard({ apiKey, onNavigate }) {
  const { stats, prevStats, loading, error } = useStats(apiKey);
  const { accounts, loading: accountsLoading, error: accountsError } = useAccounts(apiKey, {
    poll: 10000,
  });

  const counts = accounts.reduce(
    (acc, account) => {
      if (account.status === 'cooling') acc.cooling += 1;
      else if (account.status === 'disabled') acc.disabled += 1;
      else acc.active += 1;
      return acc;
    },
    { active: 0, cooling: 0, disabled: 0 }
  );

  const totalAccounts = accounts.length || Number(stats?.totalAccounts) || 0;
  const successRate =
    stats && Number.isFinite(Number(stats.successRate)) ? Number(stats.successRate) : null;
  const rateDelta = delta(stats?.successRate, prevStats?.successRate);
  const rpmHistory = Array.isArray(stats?.rpmHistory) ? stats.rpmHistory : [];
  const rpmLast60 = rpmHistory.reduce((sum, n) => sum + (Number(n) || 0), 0);

  const activeTrend = delta(stats?.activeAccounts, prevStats?.activeAccounts);
  const retries = stats?.totalRetries;

  function healthWidth(count) {
    if (!totalAccounts) return 0;
    return (count / totalAccounts) * 100;
  }

  return (
    <>
      <header className="page-header">
        <div className="page-heading">
          <h1 className="page-title">总览</h1>
          <p className="page-sub">账号池与流量状态，每 2 秒自动刷新</p>
        </div>
      </header>

      {error ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>统计数据加载失败：{error} 页面会继续自动重试。</span>
        </div>
      ) : null}

      {accountsError ? (
        <div className="result-strip result-strip-err" role="alert">
          <Icon name="alert" size={15} />
          <span>账号状态加载失败：{accountsError}</span>
        </div>
      ) : null}

      <section className="stat-grid" aria-label="关键指标">
        <StatCard
          label="总请求"
          value={stats?.totalRequests ?? null}
          trend={delta(stats?.totalRequests, prevStats?.totalRequests)}
          loading={loading}
          hint="等待首轮统计"
          icon="send"
        />
        <StatCard
          label="成功率"
          value={successRate === null ? null : Math.round(successRate * 10) / 10}
          unit="%"
          trend={rateDelta === null ? null : Math.round(rateDelta * 10) / 10}
          trendLabel="个百分点 · 较上次"
          loading={loading}
          hint="等待首轮统计"
          icon="check"
        />
        <StatCard
          label="活跃账号"
          value={stats?.activeAccounts ?? counts.active}
          trend={activeTrend}
          trendSuffix=" 个"
          loading={loading}
          hint={totalAccounts ? `共 ${totalAccounts} 个账号` : '尚未添加账号'}
          icon="users"
        />
        <StatCard
          label="每分钟请求"
          value={stats?.rpm ?? null}
          unit="RPM"
          trend={delta(stats?.rpm, prevStats?.rpm)}
          loading={loading}
          hint="最近 60 秒滚动值"
          icon="grid"
        />
      </section>

      <div className="dash-grid">
        <section className="card chart-card" aria-labelledby="rpm-chart-title">
          <div className="card-head" style={{ marginBottom: 0 }}>
            <div>
              <h2 className="card-title" id="rpm-chart-title">
                每分钟请求数
              </h2>
              <p className="card-sub">
                最近 60 秒 · 合计 {rpmLast60.toLocaleString('zh-CN')} 次请求
              </p>
            </div>
            <div style={{ textAlign: 'right' }}>
              <div className="chart-kpi">{stats?.rpm ?? '—'}</div>
              <div className="card-sub">当前 RPM</div>
            </div>
          </div>
          {loading && !stats ? (
            <div className="skeleton" style={{ height: 180, marginTop: 12 }} />
          ) : (
            <Chart data={rpmHistory} height={180} label="每分钟请求数" />
          )}
        </section>

        <section className="card health-card" aria-labelledby="health-title">
          <div className="card-head">
            <div>
              <h2 className="card-title" id="health-title">
                账号健康度
              </h2>
              <p className="card-sub">连续失败会触发自动保护</p>
            </div>
            <span className="badge badge-neutral">共 {totalAccounts} 个</span>
          </div>

          {accountsLoading && !accounts.length ? (
            <div className="skeleton" style={{ height: 96, marginTop: 8 }} />
          ) : totalAccounts === 0 ? (
            <div className="empty" style={{ padding: '24px 8px' }}>
              <span className="empty-icon">
                <Icon name="users" size={20} />
              </span>
              <p className="empty-title">还没有账号</p>
              <p className="empty-text">导入账号后，这里会显示活跃、冷却与禁用的分布。</p>
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() => onNavigate('accounts')}
              >
                去添加账号
              </button>
            </div>
          ) : (
            <>
              <div
                className="health-bar"
                role="img"
                aria-label={`账号健康度：活跃 ${counts.active} 个，冷却 ${counts.cooling} 个，已禁用 ${counts.disabled} 个`}
              >
                {counts.active > 0 ? (
                  <span
                    className="health-seg health-seg-ok"
                    style={{ width: `${healthWidth(counts.active)}%` }}
                  />
                ) : null}
                {counts.cooling > 0 ? (
                  <span
                    className="health-seg health-seg-cooling"
                    style={{ width: `${healthWidth(counts.cooling)}%` }}
                  />
                ) : null}
                {counts.disabled > 0 ? (
                  <span
                    className="health-seg health-seg-off"
                    style={{ width: `${healthWidth(counts.disabled)}%` }}
                  />
                ) : null}
              </div>

              <div className="health-legend">
                <div className="legend-row">
                  <span className="legend-dot legend-dot-ok" aria-hidden="true" />
                  活跃
                  <span className="legend-count">{counts.active}</span>
                </div>
                <div className="legend-row">
                  <span className="legend-dot legend-dot-cooling" aria-hidden="true" />
                  冷却中
                  <span className="legend-count">{counts.cooling}</span>
                </div>
                <div className="legend-row">
                  <span className="legend-dot legend-dot-off" aria-hidden="true" />
                  已禁用
                  <span className="legend-count">{counts.disabled}</span>
                </div>
              </div>

              <div className="health-foot">
                <span>
                  总重试 <span className="num">{retries ?? '—'}</span> 次
                </span>
                <button type="button" className="btn-link" onClick={() => onNavigate('accounts')}>
                  管理账号
                </button>
              </div>
            </>
          )}
        </section>
      </div>
    </>
  );
}
