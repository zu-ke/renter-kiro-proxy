package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/usage"
)

const (
	DefaultTTL         = 5 * time.Minute
	DefaultMinTokens   = 1024
	maxEntries         = 2048
	imageTokenEstimate = 1200
)

type block struct {
	hash   string
	tokens int
}

type state struct {
	blocks []block
	seen   time.Time
}

// Estimator 用前缀复用情况估算缓存读写。
// Kiro 官方不返回 cache token 字段，但前缀缓存实际生效；
// 这里记录每个前缀的 block 序列，下一次相同前缀视为 cache read，
// 新增的稳定前缀部分视为 cache write。
type Estimator struct {
	mu         sync.Mutex
	entries    map[string]*state
	ttl        time.Duration
	minTokens  int
	maxEntries int
}

var Default = NewEstimator(DefaultTTL, DefaultMinTokens)

func NewEstimator(ttl time.Duration, minTokens int) *Estimator {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if minTokens <= 0 {
		minTokens = DefaultMinTokens
	}
	return &Estimator{
		entries:    map[string]*state{},
		ttl:        ttl,
		minTokens:  minTokens,
		maxEntries: maxEntries,
	}
}

type Result struct {
	Read      int
	Write     int
	Uncached  int
	Total     int
	Estimated bool
}

// Apply 在入口为 entry 填入网关估算的缓存读写；
// 上游已经明确返回缓存字段时不覆盖。
func Apply(req *kiro.AnthropicRequest, accountID, model string, entry *usage.Entry) {
	if req == nil || entry == nil {
		return
	}
	Default.Estimate(req, accountID, model, entry)
}

func (e *Estimator) Estimate(req *kiro.AnthropicRequest, accountID, model string, entry *usage.Entry) Result {
	if req == nil {
		return Result{}
	}
	prefix, all := buildBlocks(req)
	prefixTokens := sumTokens(prefix)
	totalBlocks := sumTokens(all)
	key := conversationKey(req, accountID, model)

	read, write := 0, 0
	now := time.Now()

	e.mu.Lock()
	e.cleanupLocked(now)
	if st := e.entries[key]; st != nil && now.Sub(st.seen) <= e.ttl {
		lcp := commonPrefixTokens(st.blocks, prefix)
		if lcp >= e.minTokens {
			read = lcp
		}
	}
	if prefixTokens-read >= e.minTokens {
		write = prefixTokens - read
	}
	e.entries[key] = &state{blocks: all, seen: now}
	if len(e.entries) > e.maxEntries {
		e.evictLocked()
	}
	e.mu.Unlock()

	// 只按请求内容计算总量，避免 stream 标记、JSON 转义等请求包装差异
	// 导致同一前缀在不同协议下得到不同的缓存 token 数。
	total := totalBlocks
	if read+write > total {
		factor := float64(total) / float64(read+write)
		read = int(math.Floor(float64(read) * factor))
		write = int(math.Floor(float64(write) * factor))
	}
	if read < 0 {
		read = 0
	}
	if write < 0 {
		write = 0
	}
	uncached := total - read - write
	if uncached < 0 {
		uncached = 0
	}

	if entry != nil && !entry.CacheReported {
		if read > 0 || write > 0 {
			// 用同一套内容口径记录未缓存输入，避免与缓存字段重复。
			entry.InputTokens = total - read - write
			entry.TotalTokens = 0
			entry.SetEstimatedCache(read, write)
		}
	}
	return Result{Read: read, Write: write, Uncached: uncached, Total: total, Estimated: true}
}

func (e *Estimator) cleanupLocked(now time.Time) {
	for k, st := range e.entries {
		if now.Sub(st.seen) > e.ttl {
			delete(e.entries, k)
		}
	}
}

func (e *Estimator) evictLocked() {
	var oldestKey string
	var oldest time.Time
	for k, st := range e.entries {
		if oldestKey == "" || st.seen.Before(oldest) {
			oldestKey, oldest = k, st.seen
		}
	}
	if oldestKey != "" {
		delete(e.entries, oldestKey)
	}
}

func buildBlocks(req *kiro.AnthropicRequest) (prefix, all []block) {
	if req.System != "" {
		prefix = append(prefix, makeBlock("system:"+req.System))
	}
	for _, t := range req.Tools {
		if b, err := json.Marshal(t); err == nil {
			prefix = append(prefix, makeBlock("tool:"+string(b)))
		}
	}

	var last []block
	for i, m := range req.Messages {
		blocks := messageBlocks(m)
		if i == len(req.Messages)-1 {
			last = append(last, blocks...)
		} else {
			prefix = append(prefix, blocks...)
		}
	}
	all = make([]block, 0, len(prefix)+len(last))
	all = append(all, prefix...)
	all = append(all, last...)
	return prefix, all
}

func messageBlocks(m kiro.AnthropicMessage) []block {
	raw := strings.TrimSpace(string(m.Content))
	if raw == "" || raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var text string
		if err := json.Unmarshal(m.Content, &text); err == nil {
			return []block{makeBlock("text:" + text)}
		}
	}

	var parts []kiro.AnthropicContentBlock
	if err := json.Unmarshal(m.Content, &parts); err != nil {
		return []block{makeBlock("raw:" + raw)}
	}
	out := make([]block, 0, len(parts))
	for _, p := range parts {
		var canonical string
		switch p.Type {
		case "text":
			canonical = "text:" + p.Text
		case "tool_use":
			canonical = "tool_use:" + p.ID + ":" + p.Name + ":" + string(p.Input)
		case "tool_result":
			content, _ := json.Marshal(p.Content)
			canonical = "tool_result:" + p.ToolUseID + ":" + string(content)
		case "image":
			// 图片按固定 token 估算，不能用 base64 字符数当 token。
			key := "image:"
			if p.Source != nil {
				if p.Source.Data != "" {
					key += p.Source.Data
				} else {
					key += p.Source.URL
				}
			}
			out = append(out, makeBlockWithTokens(key, imageTokenEstimate))
			continue
		default:
			content, _ := json.Marshal(p)
			canonical = p.Type + ":" + string(content)
		}
		out = append(out, makeBlock(canonical))
	}
	return out
}

func makeBlock(s string) block {
	return makeBlockWithTokens(s, usage.EstimateTokens(s))
}

func makeBlockWithTokens(s string, tokens int) block {
	sum := sha256.Sum256([]byte(s))
	return block{hash: hex.EncodeToString(sum[:]), tokens: tokens}
}

func sumTokens(blocks []block) int {
	total := 0
	for _, b := range blocks {
		total += b.tokens
	}
	return total
}

func commonPrefixTokens(a, b []block) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	total := 0
	for i := 0; i < n; i++ {
		if a[i].hash != b[i].hash {
			break
		}
		total += a[i].tokens
	}
	return total
}

func conversationKey(req *kiro.AnthropicRequest, accountID, model string) string {
	h := sha256.New()
	h.Write([]byte(accountID))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write([]byte(req.System))
	for _, t := range req.Tools {
		if b, err := json.Marshal(t); err == nil {
			h.Write([]byte{0})
			h.Write(b)
		}
	}
	if len(req.Messages) > 0 {
		// 用规范化后的内容块而不是原始 JSON：同一段文本经 Anthropic/OpenAI/Gemini
		// 协议转换后结构不同，但上游前缀缓存是同一份内容。
		for _, b := range messageBlocks(req.Messages[0]) {
			h.Write([]byte{0})
			h.Write([]byte(b.hash))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
