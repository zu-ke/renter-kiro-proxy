package pool

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/storage"
)

// Settings 是全局调度参数，管理员可在面板调整。
type Settings struct {
	MaxRetries        int `json:"max_retries"`
	CooldownMinutes   int `json:"cooldown_minutes"`
	DisableAfterFails int `json:"disable_after_fails"`
}

func DefaultSettings() Settings {
	return Settings{MaxRetries: 3, CooldownMinutes: 5, DisableAfterFails: 6}
}

// Event 是面板诊断页展示的运行事件。
type Event struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // info / warn / error
	Type    string    `json:"type"`  // request / account / admin / quota / proxy
	Account string    `json:"account,omitempty"`
	Message string    `json:"message"`
}

// DiagStep 是单账号诊断中的一个步骤。
type DiagStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Ms     int64  `json:"ms"`
}

const maxEventBuffer = 300

// LoadSettings 从持久化后端读取设置（不存在时使用默认值）。
func (p *Pool) LoadSettings(path string) error {
	p.settingsMu.Lock()
	p.settingsPath = path
	p.settingsMu.Unlock()
	if p.kv == nil && path != "" {
		p.SetKV(storage.NewFileKV(map[string]string{"settings": path}))
	}
	if p.kv == nil {
		return nil
	}
	var s Settings
	ok, err := p.kv.Load("settings", &s)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	p.settingsMu.Lock()
	p.settings = normalizeSettings(s)
	p.settingsMu.Unlock()
	return nil
}

func normalizeSettings(s Settings) Settings {
	d := DefaultSettings()
	if s.MaxRetries < 1 || s.MaxRetries > 10 {
		s.MaxRetries = d.MaxRetries
	}
	if s.CooldownMinutes < 1 || s.CooldownMinutes > 1440 {
		s.CooldownMinutes = d.CooldownMinutes
	}
	if s.DisableAfterFails < 0 || s.DisableAfterFails > 100 {
		s.DisableAfterFails = d.DisableAfterFails
	}
	return s
}

// GetSettings 返回当前设置。
func (p *Pool) GetSettings() Settings {
	p.settingsMu.RLock()
	defer p.settingsMu.RUnlock()
	return p.settings
}

// UpdateSettings 保存设置并记录事件。
func (p *Pool) UpdateSettings(s Settings) Settings {
	s = normalizeSettings(s)
	p.settingsMu.Lock()
	p.settings = s
	p.settingsMu.Unlock()
	if p.kv != nil {
		if err := p.kv.Save("settings", s); err != nil {
			log.Printf(`{"level":"warn","msg":"persist settings failed","err":%q}`, err.Error())
		}
	}
	p.addEvent("info", "admin", "", fmt.Sprintf("更新调度设置：重试 %d 次、冷却 %d 分钟、连续失败 %d 次自动禁用", s.MaxRetries, s.CooldownMinutes, s.DisableAfterFails))
	return s
}

// addEvent 记录一条运行事件（保留最近 maxEventBuffer 条）。
func (p *Pool) addEvent(level, typ, account, message string) {
	p.evMu.Lock()
	p.events = append(p.events, Event{Time: time.Now(), Level: level, Type: typ, Account: account, Message: message})
	if len(p.events) > maxEventBuffer {
		p.events = p.events[len(p.events)-maxEventBuffer:]
	}
	p.evMu.Unlock()
	atomic.StoreInt32(&p.dirtyEvents, 1)
}

func (p *Pool) loadEvents() {
	if p.kv == nil {
		return
	}
	var evs []Event
	ok, err := p.kv.Load("events", &evs)
	if err != nil {
		log.Printf(`{"level":"warn","msg":"load events failed","err":%q}`, err.Error())
		return
	}
	if !ok {
		return
	}
	if len(evs) > maxEventBuffer {
		evs = evs[len(evs)-maxEventBuffer:]
	}
	p.evMu.Lock()
	p.events = evs
	p.evMu.Unlock()
}

func (p *Pool) persistEvents() {
	if p.kv == nil {
		return
	}
	p.evMu.Lock()
	evs := make([]Event, len(p.events))
	copy(evs, p.events)
	p.evMu.Unlock()
	if err := p.kv.Save("events", evs); err != nil {
		log.Printf(`{"level":"warn","msg":"persist events failed","err":%q}`, err.Error())
	}
}

// Events 返回最近的运行事件（新→旧）。
func (p *Pool) Events(limit int) []Event {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	if limit <= 0 || limit > len(p.events) {
		limit = len(p.events)
	}
	out := make([]Event, 0, limit)
	for i := len(p.events) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, p.events[i])
	}
	return out
}

// SetProxy 设置账号代理。空字符串表示直连。
func (p *Pool) SetProxy(id, proxyURL string) error {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return fmt.Errorf("代理地址无效: %w", err)
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return fmt.Errorf("不支持的代理协议 %q（支持 http/https/socks5/socks5h）", u.Scheme)
		}
		if u.Host == "" {
			return fmt.Errorf("代理地址缺少主机和端口")
		}
	}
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
	target.UpdateProxy(proxyURL)
	p.persist()
	if proxyURL == "" {
		p.addEvent("info", "proxy", target.Email, "已清除代理，恢复直连")
	} else {
		p.addEvent("info", "proxy", target.Email, "已设置代理 "+proxyURL)
	}
	return nil
}

// RefreshQuota 实时刷新账号额度。
func (p *Pool) RefreshQuota(ctx context.Context, id string) error {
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
			return fmt.Errorf("刷新令牌失败: %w", err)
		}
	}
	target.mu.RLock()
	token := target.AccessToken
	region := target.Region
	arn := target.ProfileArn
	email := target.Email
	target.mu.RUnlock()
	if region == "" {
		region = "us-east-1"
	}
	limits, err := kiro.GetUsageLimits(ctx, token, region, arn)
	if err != nil {
		p.addEvent("warn", "quota", email, "额度刷新失败: "+err.Error())
		return err
	}
	raw := &RawUsageData{NextDateReset: limits.NextDateReset}
	for _, b := range limits.UsageBreakdownList {
		raw.UsageBreakdownList = append(raw.UsageBreakdownList, RawUsageBreakdown{
			DisplayName:  b.DisplayName,
			ResourceType: b.ResourceType,
			Unit:         b.Unit,
			UsageLimit:   b.UsageLimit,
			CurrentUsage: b.CurrentUsage,
			OverageCap:   b.OverageCap,
			OverageRate:  b.OverageRate,
		})
	}
	target.SetQuota(raw)
	p.persist()
	p.addEvent("info", "quota", email, fmt.Sprintf("额度已刷新：%.2f / %.0f %s", raw.UsageBreakdownList[0].CurrentUsage, raw.UsageBreakdownList[0].UsageLimit, raw.UsageBreakdownList[0].Unit))
	return nil
}

// Diagnose 对单个账号执行分步诊断。
func (p *Pool) Diagnose(ctx context.Context, id string) ([]DiagStep, error) {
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
		return nil, fmt.Errorf("account %s not found", id)
	}

	steps := make([]DiagStep, 0, 5)
	target.mu.RLock()
	email := target.Email
	region := target.Region
	arn := target.ProfileArn
	expires := target.ExpiresAt
	proxyURL := target.ProxyURL
	target.mu.RUnlock()
	if region == "" {
		region = "us-east-1"
	}

	// 1) 令牌
	t0 := time.Now()
	tokenOK := true
	tokenDetail := fmt.Sprintf("令牌过期时间 %s", expires.Format("2006-01-02 15:04:05"))
	if err := p.refreshAccountToken(target); err != nil {
		tokenOK = false
		tokenDetail = "刷新失败: " + err.Error()
	} else {
		tokenDetail += "；刷新成功"
	}
	steps = append(steps, DiagStep{Name: "令牌刷新", OK: tokenOK, Detail: tokenDetail, Ms: time.Since(t0).Milliseconds()})

	// 2) 代理
	t0 = time.Now()
	proxyOK := true
	proxyDetail := "直连"
	if proxyURL != "" {
		proxyDetail = "代理 " + proxyURL
	}
	if err := kiro.TestProxy(proxyURL, region); err != nil {
		proxyOK = false
		proxyDetail += "；连接失败: " + err.Error()
	} else if proxyURL != "" {
		proxyDetail += "；连接成功"
	}
	steps = append(steps, DiagStep{Name: "网络 / 代理", OK: proxyOK, Detail: proxyDetail, Ms: time.Since(t0).Milliseconds()})

	// 3) 模型目录
	t0 = time.Now()
	target.mu.RLock()
	token := target.AccessToken
	target.mu.RUnlock()
	catalogOK := true
	catalogDetail := ""
	if models, err := kiro.ListModels(ctx, token, region, arn); err != nil {
		catalogOK = false
		catalogDetail = "拉取失败: " + err.Error()
	} else {
		catalogDetail = fmt.Sprintf("拉取成功，共 %d 个模型", len(models))
	}
	steps = append(steps, DiagStep{Name: "模型目录", OK: catalogOK, Detail: catalogDetail, Ms: time.Since(t0).Milliseconds()})

	// 4) 额度
	t0 = time.Now()
	quotaOK := true
	quotaDetail := ""
	if limits, err := kiro.GetUsageLimits(ctx, token, region, arn); err != nil {
		quotaOK = false
		quotaDetail = "获取失败: " + err.Error()
	} else if len(limits.UsageBreakdownList) > 0 {
		b := limits.UsageBreakdownList[0]
		quotaDetail = fmt.Sprintf("%.0f / %.0f %s", b.CurrentUsage, b.UsageLimit, b.Unit)
	} else {
		quotaDetail = "未返回额度明细"
	}
	steps = append(steps, DiagStep{Name: "额度查询", OK: quotaOK, Detail: quotaDetail, Ms: time.Since(t0).Milliseconds()})

	// 5) 对话请求
	t0 = time.Now()
	payload, perr := kiro.ToKiroPayload(&kiro.AnthropicRequest{
		Model:    "claude-sonnet-4-6",
		Messages: []kiro.AnthropicMessage{{Role: "user", Content: json.RawMessage(`"回复 ok"`)}},
	}, arn)
	dialogOK := true
	dialogDetail := ""
	if perr != nil {
		dialogOK = false
		dialogDetail = perr.Error()
	} else if resp, err := target.Client.SendRequest(ctx, payload); err != nil {
		dialogOK = false
		dialogDetail = err.Error()
	} else {
		resp.Body.Close()
		dialogDetail = "请求成功"
	}
	dialogMs := time.Since(t0).Milliseconds()
	steps = append(steps, DiagStep{Name: "对话请求", OK: dialogOK, Detail: dialogDetail, Ms: dialogMs})
	if !dialogOK {
		p.addEvent("warn", "account", email, "诊断：对话请求失败 — "+dialogDetail)
	} else {
		p.addEvent("info", "account", email, "诊断：全部通过")
	}

	return steps, nil
}
