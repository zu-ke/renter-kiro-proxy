package pool

import (
	"sync"
	"sync/atomic"
	"time"

	"renter-kiro-proxy/kiro"
)

// AccountStatus represents the operational state of an account.
type AccountStatus int32

const (
	StatusActive   AccountStatus = iota
	StatusCooling                // 连续失败 3 次，冷却 5 分钟
	StatusDisabled               // 连续失败 6 次或手动禁用
)

// RawUsageBreakdown mirrors one entry of usageData.usageBreakdownList.
type RawUsageBreakdown struct {
	DisplayName  string  `json:"displayName"`
	ResourceType string  `json:"resourceType"`
	Unit         string  `json:"unit"`
	UsageLimit   float64 `json:"usageLimit"`
	CurrentUsage float64 `json:"currentUsage"`
	OverageCap   float64 `json:"overageCap"`
	OverageRate  float64 `json:"overageRate"`
}

// RawUsageData mirrors usageData from the kirocc account file.
type RawUsageData struct {
	NextDateReset      float64             `json:"nextDateReset"`
	UsageBreakdownList []RawUsageBreakdown `json:"usageBreakdownList"`
}

// RawAccount mirrors the JSON format from the user's accounts file.
type RawAccount struct {
	ID           string        `json:"id"`
	Email        string        `json:"email"`
	AccessToken  string        `json:"accessToken"`
	RefreshToken string        `json:"refreshToken"`
	ExpiresAt    string        `json:"expiresAt"`
	Provider     string        `json:"provider"`
	UserID       string        `json:"userId"`
	AuthMethod   string        `json:"authMethod"`
	ClientID     string        `json:"clientId"`
	ClientSecret string        `json:"clientSecret"`
	Region       string        `json:"region"`
	ClientIDHash string        `json:"clientIdHash"`
	SSOSessionID string        `json:"ssoSessionId"`
	StartURL     string        `json:"startUrl"`
	ProfileArn   string        `json:"profileArn"`
	MachineID    string        `json:"machineId"`
	ProxyURL     string        `json:"proxy_url,omitempty"`
	UsageData    *RawUsageData `json:"usageData,omitempty"`

	// 运行时状态，持久化后重启可恢复（冷却、禁用、统计）。
	Status           string `json:"status,omitempty"`
	ManualDisabled   bool   `json:"manual_disabled,omitempty"`
	ConsecutiveFails int32  `json:"consecutive_fails,omitempty"`
	CoolingUntil     int64  `json:"cooling_until,omitempty"`
	TotalRequests    int64  `json:"total_requests,omitempty"`
	TotalSuccesses   int64  `json:"total_successes,omitempty"`
	TotalFails       int64  `json:"total_fails,omitempty"`
	Retries          int64  `json:"retries,omitempty"`
	TotalLatencyMs   int64  `json:"total_latency_ms,omitempty"`
	LastError        string `json:"last_error,omitempty"`
	LastLatencyMs    int64  `json:"last_latency_ms,omitempty"`
}

// Account holds runtime state for one Kiro account.
type Account struct {
	mu sync.RWMutex

	// Identity — never changes after creation
	ID           string
	Email        string
	ClientID     string
	ClientSecret string
	Region       string
	MachineID    string
	StartURL     string
	ProfileArn   string
	SSOSessionID string

	// Token state
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time

	// Quota snapshot (from the account file's usageData)
	QuotaLimit   float64
	QuotaUsed    float64
	QuotaUnit    string
	OverageCap   float64
	OverageRate  float64
	QuotaResetAt time.Time
	Usage        *RawUsageData

	// Per-account HTTP client
	Client   *kiro.Client
	ProxyURL string

	// Health tracking
	status           int32 // AccountStatus stored atomically
	manualDisabled   int32 // 1 = 手动禁用
	consecutiveFails int32
	coolingUntil     int64 // Unix nano
	activeRequests   int32

	// Weighted scheduling
	weight float64

	// Stats (cumulative)
	totalRequests  int64
	totalSuccesses int64
	totalFails     int64
	retries        int64
	totalLatencyMs int64
	lastLatencyMs  int64

	lastError string // guarded by mu
}

const (
	maxConsecutiveFails = 3
	disableAfterFails   = 6
	cooldownDuration    = 5 * time.Minute
	maxConcurrent       = 20
)

// NewAccount builds a runtime Account from a RawAccount.
func NewAccount(raw RawAccount, kiroVersion string) (*Account, error) {
	expiresAt, err := parseExpiresAt(raw.ExpiresAt)
	if err != nil {
		expiresAt = time.Now().Add(1 * time.Hour)
	}

	a := &Account{
		ID:           raw.ID,
		Email:        raw.Email,
		ClientID:     raw.ClientID,
		ClientSecret: raw.ClientSecret,
		Region:       raw.Region,
		MachineID:    raw.MachineID,
		StartURL:     raw.StartURL,
		ProfileArn:   raw.ProfileArn,
		SSOSessionID: raw.SSOSessionID,
		AccessToken:  raw.AccessToken,
		RefreshToken: raw.RefreshToken,
		ExpiresAt:    expiresAt,
		Usage:        raw.UsageData,
		weight:       1.0,
	}

	if u := raw.UsageData; u != nil {
		if u.NextDateReset > 0 {
			a.QuotaResetAt = time.Unix(int64(u.NextDateReset), 0)
		}
		if len(u.UsageBreakdownList) > 0 {
			b := u.UsageBreakdownList[0]
			for _, item := range u.UsageBreakdownList {
				if item.ResourceType == "CREDIT" && item.UsageLimit > 0 {
					b = item
					break
				}
			}
			a.QuotaLimit = b.UsageLimit
			a.QuotaUsed = b.CurrentUsage
			a.QuotaUnit = b.Unit
			a.OverageCap = b.OverageCap
			a.OverageRate = b.OverageRate
		}
	}

	a.Client = kiro.NewClient(raw.MachineID, kiroVersion, raw.Region, raw.ProxyURL)
	a.Client.SetAccessToken(raw.AccessToken)
	a.ProxyURL = raw.ProxyURL

	// 恢复重启前的运行时状态。
	if raw.ManualDisabled {
		atomic.StoreInt32(&a.manualDisabled, 1)
		atomic.StoreInt32(&a.status, int32(StatusDisabled))
	} else if raw.Status == "disabled" {
		atomic.StoreInt32(&a.status, int32(StatusDisabled))
	} else if raw.Status == "cooling" {
		if raw.CoolingUntil > time.Now().UnixNano() {
			atomic.StoreInt32(&a.status, int32(StatusCooling))
			atomic.StoreInt64(&a.coolingUntil, raw.CoolingUntil)
		}
	}
	atomic.StoreInt32(&a.consecutiveFails, raw.ConsecutiveFails)
	atomic.StoreInt64(&a.totalRequests, raw.TotalRequests)
	atomic.StoreInt64(&a.totalSuccesses, raw.TotalSuccesses)
	atomic.StoreInt64(&a.totalFails, raw.TotalFails)
	atomic.StoreInt64(&a.retries, raw.Retries)
	atomic.StoreInt64(&a.totalLatencyMs, raw.TotalLatencyMs)
	a.lastError = raw.LastError
	a.lastLatencyMs = raw.LastLatencyMs
	if raw.TotalRequests > 0 {
		a.updateWeight()
	}
	return a, nil
}

func parseExpiresAt(s string) (time.Time, error) {
	layouts := []string{
		"2006/01/02 15:04:05",
		"2006-01-02T15:04:05Z07:00",
		time.RFC3339,
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, nil
}

// UpdateProxy 设置账号代理。空字符串表示直连。
func (a *Account) UpdateProxy(proxyURL string) {
	a.mu.Lock()
	a.ProxyURL = proxyURL
	region := a.Region
	machineID := a.MachineID
	token := a.AccessToken
	a.mu.Unlock()
	client := kiro.NewClient(machineID, "1.0.0", region, proxyURL)
	client.SetAccessToken(token)
	a.mu.Lock()
	a.Client = client
	a.mu.Unlock()
}

// SetQuota 用 GetUsageLimits 的结果刷新账号额度。
func (a *Account) SetQuota(u *RawUsageData) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if u == nil {
		return
	}
	a.Usage = u
	if u.NextDateReset > 0 {
		a.QuotaResetAt = time.Unix(int64(u.NextDateReset), 0)
	}
	if len(u.UsageBreakdownList) > 0 {
		b := u.UsageBreakdownList[0]
		for _, item := range u.UsageBreakdownList {
			if item.ResourceType == "CREDIT" && item.UsageLimit > 0 {
				b = item
				break
			}
		}
		a.QuotaLimit = b.UsageLimit
		a.QuotaUsed = b.CurrentUsage
		a.QuotaUnit = b.Unit
		a.OverageCap = b.OverageCap
		a.OverageRate = b.OverageRate
	}
}

// Status returns the current account status.
func (a *Account) Status() AccountStatus {
	return AccountStatus(atomic.LoadInt32(&a.status))
}

// StatusString returns a human/API facing status string.
func (a *Account) StatusString() string {
	switch AccountStatus(atomic.LoadInt32(&a.status)) {
	case StatusCooling:
		return "cooling"
	case StatusDisabled:
		return "disabled"
	default:
		return "active"
	}
}

// IsAvailable reports whether the account can accept a new request.
func (a *Account) IsAvailable() bool {
	if atomic.LoadInt32(&a.manualDisabled) == 1 {
		return false
	}
	switch AccountStatus(atomic.LoadInt32(&a.status)) {
	case StatusDisabled:
		return false
	case StatusCooling:
		if time.Now().UnixNano() >= atomic.LoadInt64(&a.coolingUntil) {
			atomic.StoreInt32(&a.status, int32(StatusActive))
			atomic.StoreInt32(&a.consecutiveFails, 0)
		} else {
			return false
		}
	}
	return atomic.LoadInt32(&a.activeRequests) < maxConcurrent
}

// SetEnabled manually enables or disables an account.
func (a *Account) SetEnabled(enabled bool) {
	if enabled {
		atomic.StoreInt32(&a.manualDisabled, 0)
		atomic.StoreInt32(&a.status, int32(StatusActive))
		atomic.StoreInt32(&a.consecutiveFails, 0)
		atomic.StoreInt64(&a.coolingUntil, 0)
		a.mu.Lock()
		a.lastError = ""
		a.mu.Unlock()
	} else {
		atomic.StoreInt32(&a.manualDisabled, 1)
		atomic.StoreInt32(&a.status, int32(StatusDisabled))
	}
}

// NeedsRefresh reports whether the access token expires within 5 minutes.
func (a *Account) NeedsRefresh() bool {
	a.mu.RLock()
	t := a.ExpiresAt
	a.mu.RUnlock()
	return time.Until(t) < 5*time.Minute
}

// UpdateToken stores a refreshed token.
func (a *Account) UpdateToken(accessToken, refreshToken string, expiresIn int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.AccessToken = accessToken
	a.RefreshToken = refreshToken
	if expiresIn > 0 {
		a.ExpiresAt = time.Now().Add(time.Duration(expiresIn) * time.Second)
	} else {
		a.ExpiresAt = time.Now().Add(1 * time.Hour)
	}
	a.Client.SetAccessToken(accessToken)
}

// AcquireSlot increments the active request counter. Returns false if at capacity.
func (a *Account) AcquireSlot() bool {
	for {
		cur := atomic.LoadInt32(&a.activeRequests)
		if cur >= maxConcurrent {
			return false
		}
		if atomic.CompareAndSwapInt32(&a.activeRequests, cur, cur+1) {
			return true
		}
	}
}

// ReleaseSlot decrements the active request counter.
func (a *Account) ReleaseSlot() {
	atomic.AddInt32(&a.activeRequests, -1)
}

// RecordSuccess records a successful request.
func (a *Account) RecordSuccess(latencyMs int64) {
	atomic.StoreInt32(&a.consecutiveFails, 0)
	atomic.AddInt64(&a.totalRequests, 1)
	atomic.AddInt64(&a.totalSuccesses, 1)
	atomic.AddInt64(&a.totalLatencyMs, latencyMs)
	atomic.StoreInt64(&a.lastLatencyMs, latencyMs)
	a.mu.Lock()
	a.lastError = ""
	a.mu.Unlock()
	a.updateWeight()
}

// RecordRetry counts one failover retry attributed to this account.
func (a *Account) RecordRetry() {
	atomic.AddInt64(&a.retries, 1)
}

// RecordFailure records a failed request: 连续失败 3 次冷却（时长可配），
// 达到 disableAfter 次自动禁用（0 表示不自动禁用）。
func (a *Account) RecordFailure(reason string, cooldown time.Duration, disableAfter int) {
	fails := atomic.AddInt32(&a.consecutiveFails, 1)
	atomic.AddInt64(&a.totalFails, 1)
	atomic.AddInt64(&a.totalRequests, 1)
	a.mu.Lock()
	a.lastError = reason
	a.mu.Unlock()
	a.updateWeight()
	if disableAfter > 0 && int(fails) >= disableAfter {
		atomic.StoreInt32(&a.status, int32(StatusDisabled))
	} else if int(fails) >= maxConsecutiveFails && atomic.LoadInt32(&a.manualDisabled) == 0 {
		atomic.StoreInt64(&a.coolingUntil, time.Now().Add(cooldown).UnixNano())
		atomic.StoreInt32(&a.status, int32(StatusCooling))
	}
}

func (a *Account) updateWeight() {
	total := atomic.LoadInt64(&a.totalRequests)
	successes := atomic.LoadInt64(&a.totalSuccesses)
	a.mu.Lock()
	if total == 0 {
		a.weight = 1.0
	} else {
		a.weight = float64(successes) / float64(total)
	}
	a.mu.Unlock()
}

// Weight returns the current scheduling weight.
func (a *Account) Weight() float64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.weight
}

// Quota is the quota snapshot exposed to the API.
type Quota struct {
	Limit       float64   `json:"limit"`
	Used        float64   `json:"used"`
	Unit        string    `json:"unit"`
	OverageCap  float64   `json:"overage_cap"`
	OverageRate float64   `json:"overage_rate"`
	ResetAt     time.Time `json:"reset_at"`
}

// AccountStats is a sanitized stats snapshot (no tokens).
type AccountStats struct {
	ID              string    `json:"id"`
	Email           string    `json:"email"`
	Status          string    `json:"status"`
	Weight          float64   `json:"weight"`
	ActiveRequests  int32     `json:"active_requests"`
	TotalRequests   int64     `json:"total_requests"`
	SuccessRate     float64   `json:"success_rate"`
	AvgLatencyMs    float64   `json:"avg_latency_ms"`
	ExpiresAt       time.Time `json:"expires_at"`
	CoolingUntil    time.Time `json:"cooling_until,omitempty"`
	ConsecutiveFail int32     `json:"consecutive_fails"`
	TotalFails      int64     `json:"total_fails"`
	Retries         int64     `json:"retries"`
	LastError       string    `json:"last_error,omitempty"`
	Quota           *Quota    `json:"quota,omitempty"`
	ProxyURL        string    `json:"proxy_url,omitempty"`
}

func (a *Account) Stats() AccountStats {
	total := atomic.LoadInt64(&a.totalRequests)
	succ := atomic.LoadInt64(&a.totalSuccesses)
	latSum := atomic.LoadInt64(&a.totalLatencyMs)

	var successRate, avgLat float64
	if total > 0 {
		successRate = float64(succ) / float64(total)
		avgLat = float64(latSum) / float64(total)
	}

	a.mu.RLock()
	expiresAt := a.ExpiresAt
	lastErr := a.lastError
	quotaLimit := a.QuotaLimit
	quotaUsed := a.QuotaUsed
	quotaUnit := a.QuotaUnit
	overageCap := a.OverageCap
	overageRate := a.OverageRate
	quotaReset := a.QuotaResetAt
	proxyURL := a.ProxyURL
	a.mu.RUnlock()

	s := AccountStats{
		ID:              a.ID,
		Email:           a.Email,
		Status:          a.StatusString(),
		Weight:          a.Weight(),
		ActiveRequests:  atomic.LoadInt32(&a.activeRequests),
		TotalRequests:   total,
		SuccessRate:     successRate,
		AvgLatencyMs:    avgLat,
		ExpiresAt:       expiresAt,
		ConsecutiveFail: atomic.LoadInt32(&a.consecutiveFails),
		TotalFails:      atomic.LoadInt64(&a.totalFails),
		Retries:         atomic.LoadInt64(&a.retries),
		LastError:       lastErr,
		ProxyURL:        proxyURL,
	}
	if q := atomic.LoadInt64(&a.coolingUntil); q > 0 {
		s.CoolingUntil = time.Unix(0, q)
	}
	if quotaLimit > 0 || quotaUsed > 0 {
		s.Quota = &Quota{
			Limit:       quotaLimit,
			Used:        quotaUsed,
			Unit:        quotaUnit,
			OverageCap:  overageCap,
			OverageRate: overageRate,
			ResetAt:     quotaReset,
		}
	}
	return s
}
