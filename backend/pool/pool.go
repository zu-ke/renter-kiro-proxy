package pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/storage"
	"renter-kiro-proxy/usage"
)

// isClientError 判断上游错误是否是请求本身的问题（400/404/422），
// 这类错误不应该记到账号头上，也不需要换号重试。
func isClientError(err error) bool {
	var ue *kiro.UpstreamError
	if errors.As(err, &ue) {
		switch ue.Status {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
			return true
		}
	}
	return false
}

type Pool struct {
	mu            sync.RWMutex
	accounts      []*Account
	kiroVersion   string
	persistPath   string
	kv            storage.KV
	dirtyAccounts int32
	dirtyStats    int32
	dirtyEvents   int32
	totalRequests int64
	totalSuccess  int64
	totalFailure  int64
	totalRetries  int64
	rpmBuf        [60]int64
	rpmIdx        int
	rpmLock       sync.Mutex
	lastSec       int64

	settingsMu   sync.RWMutex
	settings     Settings
	settingsPath string

	evMu   sync.Mutex
	events []Event
}

func NewPool(kiroVersion string) *Pool {
	p := &Pool{kiroVersion: kiroVersion, settings: DefaultSettings()}
	go p.refreshLoop()
	go p.rpmTicker()
	go p.stateLoop()
	return p
}

func (p *Pool) Size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.accounts)
}

// SetKV 设置持久化后端（文件或 PostgreSQL）。
func (p *Pool) SetKV(kv storage.KV) { p.kv = kv }

// LoadState 从持久化后端加载账号、设置、事件与统计。
func (p *Pool) LoadState() error {
	if p.kv == nil {
		return nil
	}
	var raws []RawAccount
	ok, err := p.kv.Load("accounts", &raws)
	if err != nil {
		return fmt.Errorf("load accounts: %w", err)
	}
	if ok {
		p.loadRawAccounts(raws)
	}
	var st Settings
	if ok, err = p.kv.Load("settings", &st); err != nil {
		log.Printf(`{"level":"warn","msg":"load settings failed","err":%q}`, err.Error())
	} else if ok {
		p.settingsMu.Lock()
		p.settings = normalizeSettings(st)
		p.settingsMu.Unlock()
	}
	p.loadEvents()
	p.loadStats()
	return nil
}

func (p *Pool) loadRawAccounts(raws []RawAccount) {
	var loaded int
	for _, raw := range raws {
		if _, err := p.addAccount(raw, false); err != nil {
			log.Printf(`{"level":"warn","msg":"skip","email":%q,"err":%q}`, raw.Email, err.Error())
			continue
		}
		loaded++
	}
	log.Printf(`{"level":"info","msg":"accounts loaded","count":%d}`, loaded)
}

// LoadFile 以 accounts 文件初始化文件后端并加载（兼容旧配置）。
func (p *Pool) LoadFile(path string) error {
	p.persistPath = path
	if p.kv == nil && path != "" {
		p.SetKV(storage.NewFileKV(map[string]string{"accounts": path}))
	}
	var raws []RawAccount
	ok, err := p.kv.Load("accounts", &raws)
	if err != nil {
		return err
	}
	if ok {
		p.loadRawAccounts(raws)
	}
	return nil
}

func (p *Pool) AddAccount(raw RawAccount) (string, error) {
	return p.addAccount(raw, true)
}

func (p *Pool) addAccount(raw RawAccount, save bool) (string, error) {
	acct, err := NewAccount(raw, p.kiroVersion)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	for _, a := range p.accounts {
		if a.ID == acct.ID {
			p.mu.Unlock()
			return "", fmt.Errorf("account %s already exists", acct.ID)
		}
	}
	p.accounts = append(p.accounts, acct)
	p.mu.Unlock()
	if save {
		p.persist()
	}
	return acct.ID, nil
}

func (p *Pool) RemoveAccount(id string) bool {
	p.mu.Lock()
	found := false
	for i, a := range p.accounts {
		if a.ID == id {
			p.accounts = append(p.accounts[:i], p.accounts[i+1:]...)
			found = true
			break
		}
	}
	p.mu.Unlock()
	if found {
		p.persist()
	}
	return found
}

// snapshotRaw 在锁内复制账号及其运行时状态。
func (p *Pool) snapshotRaw() []RawAccount {
	p.mu.RLock()
	defer p.mu.RUnlock()
	raws := make([]RawAccount, 0, len(p.accounts))
	for _, a := range p.accounts {
		a.mu.RLock()
		raw := RawAccount{
			ID:           a.ID,
			Email:        a.Email,
			AccessToken:  a.AccessToken,
			RefreshToken: a.RefreshToken,
			ExpiresAt:    a.ExpiresAt.Format("2006/01/02 15:04:05"),
			Region:       a.Region,
			ClientID:     a.ClientID,
			ClientSecret: a.ClientSecret,
			MachineID:    a.MachineID,
			StartURL:     a.StartURL,
			ProfileArn:   a.ProfileArn,
			SSOSessionID: a.SSOSessionID,
			ProxyURL:     a.ProxyURL,
			UsageData:    a.Usage,
			LastError:    a.lastError,
		}
		a.mu.RUnlock()
		raw.Status = a.StatusString()
		raw.ManualDisabled = atomic.LoadInt32(&a.manualDisabled) == 1
		raw.ConsecutiveFails = atomic.LoadInt32(&a.consecutiveFails)
		raw.CoolingUntil = atomic.LoadInt64(&a.coolingUntil)
		raw.TotalRequests = atomic.LoadInt64(&a.totalRequests)
		raw.TotalSuccesses = atomic.LoadInt64(&a.totalSuccesses)
		raw.TotalFails = atomic.LoadInt64(&a.totalFails)
		raw.Retries = atomic.LoadInt64(&a.retries)
		raw.TotalLatencyMs = atomic.LoadInt64(&a.totalLatencyMs)
		raw.LastLatencyMs = atomic.LoadInt64(&a.lastLatencyMs)
		raws = append(raws, raw)
	}
	return raws
}

// persist 立即写入账号列表（账号增删、禁用、额度刷新等管理操作）。
func (p *Pool) persist() {
	if p.kv == nil {
		return
	}
	raws := p.snapshotRaw()
	if err := p.kv.Save("accounts", raws); err != nil {
		log.Printf(`{"level":"warn","msg":"persist accounts failed","err":%q}`, err.Error())
	}
}

func (p *Pool) markAccountsDirty() { atomic.StoreInt32(&p.dirtyAccounts, 1) }
func (p *Pool) markStatsDirty()    { atomic.StoreInt32(&p.dirtyStats, 1) }

type persistedStats struct {
	TotalRequests int64 `json:"total_requests"`
	TotalSuccess  int64 `json:"total_success"`
	TotalFailure  int64 `json:"total_failure"`
	TotalRetries  int64 `json:"total_retries"`
}

func (p *Pool) persistStats() {
	if p.kv == nil {
		return
	}
	st := persistedStats{
		TotalRequests: atomic.LoadInt64(&p.totalRequests),
		TotalSuccess:  atomic.LoadInt64(&p.totalSuccess),
		TotalFailure:  atomic.LoadInt64(&p.totalFailure),
		TotalRetries:  atomic.LoadInt64(&p.totalRetries),
	}
	if err := p.kv.Save("stats", st); err != nil {
		log.Printf(`{"level":"warn","msg":"persist stats failed","err":%q}`, err.Error())
	}
}

func (p *Pool) loadStats() {
	var st persistedStats
	ok, err := p.kv.Load("stats", &st)
	if err != nil || !ok {
		return
	}
	atomic.StoreInt64(&p.totalRequests, st.TotalRequests)
	atomic.StoreInt64(&p.totalSuccess, st.TotalSuccess)
	atomic.StoreInt64(&p.totalFailure, st.TotalFailure)
	atomic.StoreInt64(&p.totalRetries, st.TotalRetries)
}

// stateLoop 每 5 秒把脏状态刷入持久化后端，避免高频请求时反复全量写盘。
func (p *Pool) stateLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for range tick.C {
		p.FlushDirty()
	}
}

func (p *Pool) FlushDirty() {
	if atomic.SwapInt32(&p.dirtyAccounts, 0) == 1 {
		p.persist()
	}
	if atomic.SwapInt32(&p.dirtyStats, 0) == 1 {
		p.persistStats()
	}
	if atomic.SwapInt32(&p.dirtyEvents, 0) == 1 {
		p.persistEvents()
	}
}

// Flush 在进程退出前强制写入全部状态。
func (p *Pool) Flush() {
	p.persist()
	p.persistStats()
	p.persistEvents()
}

func (p *Pool) GetAccount(id string) (map[string]interface{}, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, a := range p.accounts {
		if a.ID == id {
			s := a.Stats()
			return map[string]interface{}{
				"id":     s.ID,
				"email":  s.Email,
				"status": s.Status,
				"weight": s.Weight,
			}, true
		}
	}
	return nil, false
}

func (p *Pool) ListAccounts() []map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]map[string]interface{}, 0, len(p.accounts))
	for _, a := range p.accounts {
		s := a.Stats()
		out = append(out, map[string]interface{}{
			"id":                s.ID,
			"email":             s.Email,
			"status":            s.Status,
			"weight":            s.Weight,
			"active_requests":   s.ActiveRequests,
			"total_requests":    s.TotalRequests,
			"success_rate":      s.SuccessRate,
			"avg_latency_ms":    s.AvgLatencyMs,
			"expires_at":        s.ExpiresAt,
			"consecutive_fails": s.ConsecutiveFail,
			"total_fails":       s.TotalFails,
			"retries":           s.Retries,
			"last_error":        s.LastError,
			"quota":             s.Quota,
			"proxy_url":         s.ProxyURL,
		})
	}
	return out
}

// AccountCreds 返回一个可用账号的凭据，用于拉取模型目录。
func (p *Pool) AccountCreds() (string, string, string, error) {
	p.mu.RLock()
	var target *Account
	for _, a := range p.accounts {
		if a.ProfileArn != "" && a.IsAvailable() {
			target = a
			break
		}
	}
	if target == nil {
		for _, a := range p.accounts {
			if a.ProfileArn != "" {
				target = a
				break
			}
		}
	}
	p.mu.RUnlock()
	if target == nil {
		return "", "", "", fmt.Errorf("no account with profileArn available")
	}
	if target.NeedsRefresh() {
		if err := p.refreshAccountToken(target); err != nil {
			return "", "", "", err
		}
	}
	target.mu.RLock()
	token := target.AccessToken
	region := target.Region
	arn := target.ProfileArn
	target.mu.RUnlock()
	if region == "" {
		region = "us-east-1"
	}
	return token, region, arn, nil
}

func (p *Pool) PickProfileArn() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, a := range p.accounts {
		if a.IsAvailable() && a.ProfileArn != "" {
			return a.ProfileArn
		}
	}
	return ""
}

func (p *Pool) pick() *Account {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var candidates []*Account
	var weights []float64
	total := 0.0
	for _, a := range p.accounts {
		if !a.IsAvailable() {
			continue
		}
		w := a.Weight()
		candidates = append(candidates, a)
		weights = append(weights, w)
		total += w
	}
	if len(candidates) == 0 {
		return nil
	}
	r := rand.Float64() * total
	cum := 0.0
	for i, w := range weights {
		cum += w
		if r <= cum {
			return candidates[i]
		}
	}
	return candidates[len(candidates)-1]
}

func (p *Pool) SendRequest(ctx context.Context, payload []byte) (*http.Response, error) {
	return p.SendRequestTraced(ctx, payload, nil)
}

// SendRequestTraced 与 SendRequest 相同，但会把每次账号尝试写入 trace，供使用日志记录。
func (p *Pool) SendRequestTraced(ctx context.Context, payload []byte, trace *usage.Trace) (*http.Response, error) {
	maxRetries := p.GetSettings().MaxRetries
	if maxRetries < 1 {
		maxRetries = 1
	}
	cooldown := time.Duration(p.GetSettings().CooldownMinutes) * time.Minute
	disableAfter := p.GetSettings().DisableAfterFails

	record := func(acct *Account, status int, errMsg string, retried bool, dur int64) {
		if trace == nil {
			return
		}
		id, email := "", ""
		if acct != nil {
			id, email = acct.ID, acct.Email
		}
		trace.Record(usage.Attempt{
			AccountID:  id,
			Email:      email,
			Status:     status,
			Error:      errMsg,
			Retried:    retried,
			DurationMs: dur,
		})
	}

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		acct := p.pick()
		if acct == nil {
			record(nil, 0, "no available accounts in pool", false, 0)
			return nil, fmt.Errorf("no available accounts in pool")
		}
		if attempt > 0 {
			acct.RecordRetry()
			atomic.AddInt64(&p.totalRetries, 1)
			p.markAccountsDirty()
			p.markStatsDirty()
		}
		if acct.NeedsRefresh() {
			if err := p.refreshAccountToken(acct); err != nil {
				record(acct, 0, "刷新令牌失败: "+err.Error(), attempt+1 < maxRetries, 0)
				p.failAccount(acct, "刷新令牌失败: "+err.Error(), cooldown, disableAfter)
				lastErr = err
				continue
			}
		}
		if !acct.AcquireSlot() {
			record(acct, 0, "account concurrency limit reached", attempt+1 < maxRetries, 0)
			continue
		}
		start := time.Now()
		resp, err := acct.Client.SendRequest(ctx, payload)
		latency := time.Since(start).Milliseconds()
		acct.ReleaseSlot()
		if err != nil {
			status := 0
			var ue *kiro.UpstreamError
			if errors.As(err, &ue) {
				status = ue.Status
			}
			if isClientError(err) {
				// 请求本身有问题：不计入账号失败，也不重试
				record(acct, status, err.Error(), false, latency)
				atomic.AddInt64(&p.totalFailure, 1)
				return nil, err
			}
			record(acct, status, err.Error(), attempt+1 < maxRetries, latency)
			p.failAccount(acct, err.Error(), cooldown, disableAfter)
			lastErr = err
			atomic.AddInt64(&p.totalFailure, 1)
			continue
		}
		record(acct, 200, "", false, latency)
		acct.RecordSuccess(latency)
		atomic.AddInt64(&p.totalRequests, 1)
		atomic.AddInt64(&p.totalSuccess, 1)
		p.recordRPM()
		p.markAccountsDirty()
		p.markStatsDirty()
		return resp, nil
	}
	atomic.AddInt64(&p.totalRequests, 1)
	return nil, fmt.Errorf("all retries exhausted: %w", lastErr)
}

// failAccount 记录账号失败并在状态变化（冷却/禁用）时写入事件。
func (p *Pool) failAccount(acct *Account, reason string, cooldown time.Duration, disableAfter int) {
	before := acct.StatusString()
	acct.RecordFailure(reason, cooldown, disableAfter)
	after := acct.StatusString()
	p.markAccountsDirty()
	p.markStatsDirty()
	if after != before {
		switch after {
		case "cooling":
			p.addEvent("warn", "account", acct.Email, fmt.Sprintf("连续失败进入冷却（%d 分钟）：%s", int(cooldown.Minutes()), reason))
		case "disabled":
			p.addEvent("error", "account", acct.Email, "连续失败达到阈值，已自动禁用："+reason)
		}
	} else {
		p.addEvent("warn", "request", acct.Email, "请求失败："+reason)
	}
}

// SetAccountEnabled manually enables or disables an account and persists the change.
func (p *Pool) SetAccountEnabled(id string, enabled bool) error {
	p.mu.RLock()
	var target *Account
	for _, a := range p.accounts {
		if a.ID == id {
			target = a
			break
		}
	}
	p.mu.RUnlock()
	if target == nil {
		return fmt.Errorf("account %s not found", id)
	}
	target.SetEnabled(enabled)
	p.persist()
	return nil
}

func (p *Pool) TestAccount(ctx context.Context, id string) error {
	p.mu.RLock()
	var target *Account
	for _, a := range p.accounts {
		if a.ID == id {
			target = a
			break
		}
	}
	p.mu.RUnlock()
	if target == nil {
		return fmt.Errorf("account %s not found", id)
	}
	if target.NeedsRefresh() {
		if err := p.refreshAccountToken(target); err != nil {
			return fmt.Errorf("token refresh failed: %w", err)
		}
	}
	payload, perr := kiro.ToKiroPayload(&kiro.AnthropicRequest{
		Model:    "claude-sonnet-4-6",
		Messages: []kiro.AnthropicMessage{{Role: "user", Content: json.RawMessage(`"ping"`)}},
	}, target.ProfileArn)
	if perr != nil {
		return perr
	}
	resp, err := target.Client.SendRequest(ctx, payload)
	if err != nil {
		if !isClientError(err) {
			target.RecordFailure(err.Error(),
				time.Duration(p.GetSettings().CooldownMinutes)*time.Minute,
				p.GetSettings().DisableAfterFails)
		}
		return err
	}
	resp.Body.Close()
	target.RecordSuccess(0)
	return nil
}

func (p *Pool) RefreshAccount(id string) error {
	p.mu.RLock()
	var target *Account
	for _, a := range p.accounts {
		if a.ID == id {
			target = a
			break
		}
	}
	p.mu.RUnlock()
	if target == nil {
		return fmt.Errorf("account %s not found", id)
	}
	return p.refreshAccountToken(target)
}

func (p *Pool) refreshAccountToken(a *Account) error {
	a.mu.RLock()
	region := a.Region
	startURL := a.StartURL
	clientID := a.ClientID
	clientSecret := a.ClientSecret
	refreshToken := a.RefreshToken
	a.mu.RUnlock()
	if region == "" {
		region = "us-east-1"
	}
	newAccess, newRefresh, expiresIn, err := doTokenRefresh(startURL, region, clientID, clientSecret, refreshToken)
	if err != nil {
		return err
	}
	a.UpdateToken(newAccess, newRefresh, expiresIn)
	p.persist()
	return nil
}

func doTokenRefresh(_ string, region, clientID, clientSecret, refreshToken string) (string, string, int64, error) {
	if region == "" {
		region = "us-east-1"
	}
	// AWS IAM Identity Center (sso-oidc) 的 token 端点固定为 oidc.{region}.amazonaws.com，
	// 不能用账号里的 startUrl（那是 SSO 门户地址，拼 /token 会 404）。
	tokenURL := fmt.Sprintf("https://oidc.%s.amazonaws.com/token", region)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("refresh_token", refreshToken)
	req, err := http.NewRequest("POST", tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "aws-sdk-js/3.0.0")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("token refresh failed: %s", resp.Status)
	}
	var tr struct {
		// AWS SSO OIDC 返回 snake_case；兼容部分实现返回的 camelCase
		AccessToken   string `json:"access_token"`
		RefreshToken  string `json:"refresh_token"`
		ExpiresIn     int64  `json:"expires_in"`
		AccessTokenC  string `json:"accessToken"`
		RefreshTokenC string `json:"refreshToken"`
		ExpiresInC    int64  `json:"expiresIn"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", "", 0, err
	}
	if tr.AccessToken == "" {
		tr.AccessToken = tr.AccessTokenC
	}
	if tr.RefreshToken == "" {
		tr.RefreshToken = tr.RefreshTokenC
	}
	if tr.ExpiresIn == 0 {
		tr.ExpiresIn = tr.ExpiresInC
	}
	if tr.AccessToken == "" {
		return "", "", 0, fmt.Errorf("token refresh returned empty access token")
	}
	if tr.RefreshToken == "" {
		tr.RefreshToken = refreshToken
	}
	return tr.AccessToken, tr.RefreshToken, tr.ExpiresIn, nil
}

func newRefresher() interface{} { return nil }

func (p *Pool) Stats() map[string]interface{} {
	p.mu.RLock()
	total := len(p.accounts)
	active := 0
	for _, a := range p.accounts {
		if a.IsAvailable() {
			active++
		}
	}
	p.mu.RUnlock()
	req := atomic.LoadInt64(&p.totalRequests)
	suc := atomic.LoadInt64(&p.totalSuccess)
	successRate := 0.0
	if req > 0 {
		successRate = float64(suc) / float64(req) * 100
	}
	return map[string]interface{}{
		"totalAccounts":  total,
		"activeAccounts": active,
		"totalRequests":  req,
		"totalSuccess":   suc,
		"totalFailure":   atomic.LoadInt64(&p.totalFailure),
		"totalRetries":   atomic.LoadInt64(&p.totalRetries),
		"successRate":    successRate,
		"rpm":            p.currentRPM(),
		"rpmHistory":     p.rpmHistory(),
	}
}

func (p *Pool) recordRPM() {
	p.rpmLock.Lock()
	defer p.rpmLock.Unlock()
	now := time.Now().Unix()
	if now != p.lastSec {
		p.lastSec = now
		p.rpmIdx = (p.rpmIdx + 1) % 60
		p.rpmBuf[p.rpmIdx] = 0
	}
	p.rpmBuf[p.rpmIdx]++
}

func (p *Pool) currentRPM() int64 {
	p.rpmLock.Lock()
	defer p.rpmLock.Unlock()
	var total int64
	for _, v := range p.rpmBuf {
		total += v
	}
	return total
}

func (p *Pool) rpmHistory() []int64 {
	p.rpmLock.Lock()
	defer p.rpmLock.Unlock()
	out := make([]int64, 60)
	for i := 0; i < 60; i++ {
		idx := (p.rpmIdx - i + 60) % 60
		out[59-i] = p.rpmBuf[idx]
	}
	return out
}

func (p *Pool) rpmTicker() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for range tick.C {
		p.rpmLock.Lock()
		now := time.Now().Unix()
		if now != p.lastSec {
			p.lastSec = now
			p.rpmIdx = (p.rpmIdx + 1) % 60
			p.rpmBuf[p.rpmIdx] = 0
		}
		p.rpmLock.Unlock()
	}
}

func (p *Pool) refreshLoop() {
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for range tick.C {
		p.mu.RLock()
		accounts := make([]*Account, len(p.accounts))
		copy(accounts, p.accounts)
		p.mu.RUnlock()
		for _, a := range accounts {
			if a.NeedsRefresh() {
				if err := p.refreshAccountToken(a); err != nil {
					log.Printf(`{"level":"warn","msg":"refresh failed","email":%q,"err":%q}`, a.Email, err.Error())
				}
			}
		}
	}
}
