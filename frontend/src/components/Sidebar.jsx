import { Icon } from './Icons.jsx';

const GROUPS = [
  {
    label: '监控',
    items: [
      { id: 'dashboard', label: '总览', icon: 'grid' },
      { id: 'logs', label: '使用日志', icon: 'clock' },
      { id: 'events', label: '诊断', icon: 'activity' },
    ],
  },
  {
    label: '运行',
    items: [
      { id: 'chat', label: '测试对话', icon: 'chat' },
      { id: 'accounts', label: '账号管理', icon: 'users' },
      { id: 'models', label: '模型列表', icon: 'models' },
    ],
  },
  {
    label: '配置',
    items: [
      { id: 'apikeys', label: 'API 密钥', icon: 'key' },
      { id: 'settings', label: '设置', icon: 'settings' },
    ],
  },
];

const ALL_ITEMS = GROUPS.flatMap((group) => group.items);

// 移动端 tab bar 最多 5 项：保留高频入口，其余页面仍可通过桌面侧边栏访问。
const MOBILE_ITEMS = ['dashboard', 'logs', 'accounts', 'models', 'events', 'settings']
  .map((id) => ALL_ITEMS.find((item) => item.id === id))
  .filter(Boolean);

export function Sidebar({ currentPage, onNavigate, theme, onThemeToggle }) {
  const dark = theme === 'dark';
  const themeLabel = dark ? '浅色模式' : '深色模式';

  return (
    <>
      <aside className="sidebar" aria-label="主导航">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            R
          </span>
          <div className="brand-text">
            <div className="brand-name">Renter Kiro Proxy</div>
            <div className="brand-sub">管理面板</div>
          </div>
        </div>

        <nav className="nav">
          {GROUPS.map((group) => (
            <div key={group.label}>
              <div className="nav-group-label" aria-hidden="true">
                {group.label}
              </div>
              {group.items.map((item) => {
                const active = currentPage === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    className="nav-item"
                    onClick={() => onNavigate(item.id)}
                    aria-current={active ? 'page' : undefined}
                    aria-label={item.label}
                  >
                    <span className="nav-icon">
                      <Icon name={item.icon} size={19} />
                    </span>
                    <span className="nav-label">{item.label}</span>
                    <span className="nav-tip" aria-hidden="true">
                      {item.label}
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
        </nav>

        <div className="sidebar-foot">
          <button
            type="button"
            className="nav-item"
            onClick={onThemeToggle}
            aria-label={themeLabel}
          >
            <span className="nav-icon">
              <Icon name={dark ? 'sun' : 'moon'} size={18} />
            </span>
            <span className="nav-label">{themeLabel}</span>
            <span className="nav-tip" aria-hidden="true">
              {themeLabel}
            </span>
          </button>
          <div className="sidebar-note">本地控制台 · 每 2 秒刷新</div>
        </div>
      </aside>

      <nav className="tabbar" aria-label="主导航">
        {MOBILE_ITEMS.map((item) => {
          const active = currentPage === item.id;
          return (
            <button
              key={item.id}
              type="button"
              className="tab-item"
              onClick={() => onNavigate(item.id)}
              aria-current={active ? 'page' : undefined}
            >
              <Icon name={item.icon} size={21} />
              <span>{item.label}</span>
            </button>
          );
        })}
      </nav>
    </>
  );
}
