package usage

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Attempt 是一次上游请求尝试。
type Attempt struct {
	AccountID  string `json:"account_id"`
	Email      string `json:"email,omitempty"`
	Status     int    `json:"status"`
	Error      string `json:"error,omitempty"`
	Retried    bool   `json:"retried"`
	DurationMs int64  `json:"duration_ms"`
}

// Trace 由账号池在重试过程中填充。
type Trace struct {
	Attempts []Attempt
}

func (t *Trace) Record(a Attempt) {
	if t != nil {
		t.Attempts = append(t.Attempts, a)
	}
}

func (t *Trace) LastAccount() (string, string) {
	if t == nil || len(t.Attempts) == 0 {
		return "", ""
	}
	last := t.Attempts[len(t.Attempts)-1]
	return last.AccountID, last.Email
}

// Entry 是一次 API 调用的完整日志。
type Entry struct {
	ID          string    `json:"id"`
	Time        time.Time `json:"time"`
	Protocol    string    `json:"protocol"`
	Endpoint    string    `json:"endpoint"`
	Model       string    `json:"model"`
	AccountID   string    `json:"account_id"`
	AccountMail string    `json:"account_email,omitempty"`
	Stream      bool      `json:"stream"`
	Success     bool      `json:"success"`
	HTTPStatus  int       `json:"http_status"`

	Structured      bool   `json:"structured,omitempty"`
	StructuredValid bool   `json:"structured_valid,omitempty"`
	StructuredError string `json:"structured_error,omitempty"`

	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	CacheReported    bool    `json:"cache_reported,omitempty"`
	CacheEstimated   bool    `json:"cache_estimated,omitempty"`
	TotalTokens      int     `json:"total_tokens"`
	Credits          float64 `json:"credits,omitempty"`
	TokensEstimated  bool    `json:"tokens_estimated,omitempty"`

	FirstTokenMs int64   `json:"first_token_ms"`
	BodyMs       int64   `json:"body_ms"`
	TotalMs      int64   `json:"total_ms"`
	SpeedTPS     float64 `json:"speed_tps"`

	RequestBody  string `json:"request_body,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
	Error        string `json:"error,omitempty"`

	Attempts     []Attempt `json:"attempts,omitempty"`
	RetryCodes   []int     `json:"retry_codes,omitempty"`
	NoRetryCodes []int     `json:"no_retry_codes,omitempty"`
	RetryErrors  []string  `json:"retry_errors,omitempty"`

	started       time.Time
	firstToken    time.Time
	bodyEnd       time.Time
	finishedAt    time.Time
	bodyLimit     int
	respTruncated bool
}

const defaultBodyLimit = 16 * 1024

func NewEntry(protocol, endpoint, model string, stream bool, bodyLimit int) *Entry {
	if bodyLimit <= 0 {
		bodyLimit = defaultBodyLimit
	}
	return &Entry{
		ID:         randomID(),
		Time:       time.Now().UTC(),
		Protocol:   protocol,
		Endpoint:   endpoint,
		Model:      model,
		Stream:     stream,
		HTTPStatus: 200,
		started:    time.Now(),
		bodyLimit:  bodyLimit,
	}
}

func randomID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().String()))[:16]
	}
	return hex.EncodeToString(b)
}

func truncate(s string, limit int, truncated *bool) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	if truncated != nil {
		*truncated = true
	}
	return s[:limit] + "\n…(truncated)"
}

func (e *Entry) SetRequest(body []byte) {
	e.RequestBody = truncate(string(body), e.bodyLimit, nil)
}

// SetResponse 用于非流式：直接保存完整响应。
func (e *Entry) SetResponse(body string) {
	e.ResponseBody = truncate(body, e.bodyLimit, &e.respTruncated)
}

// AppendResponse 用于流式：追加 SSE 片段，超过上限后停止写入。
func (e *Entry) AppendResponse(chunk string) {
	if e.respTruncated {
		return
	}
	if len(e.ResponseBody)+len(chunk) > e.bodyLimit {
		remaining := e.bodyLimit - len(e.ResponseBody)
		if remaining > 0 {
			e.ResponseBody += chunk[:remaining]
		}
		e.ResponseBody += "\n…(truncated)"
		e.respTruncated = true
		return
	}
	e.ResponseBody += chunk
}

func (e *Entry) SetUsage(input, output, cacheRead, cacheWrite, total int) {
	if input > 0 {
		e.InputTokens = input
	}
	if output > 0 {
		e.OutputTokens = output
	}
	if cacheRead > 0 {
		e.CacheReadTokens = cacheRead
	}
	if cacheWrite > 0 {
		e.CacheWriteTokens = cacheWrite
	}
	if total > 0 {
		e.TotalTokens = total
	}
}

// SetCacheUsage 使用上游明确返回的缓存 token；reported 为 false 时不覆盖估算值。
func (e *Entry) SetCacheUsage(read, write int, reported bool) {
	if !reported {
		return
	}
	e.CacheReadTokens = max(0, read)
	e.CacheWriteTokens = max(0, write)
	e.CacheReported = true
	e.CacheEstimated = false
}

// SetEstimatedCache 写入网关基于前缀复用的缓存估算。
func (e *Entry) SetEstimatedCache(read, write int) {
	if e.CacheReported {
		return
	}
	e.CacheReadTokens = max(0, read)
	e.CacheWriteTokens = max(0, write)
	e.CacheEstimated = true
}

// UncachedInputTokens 返回未命中缓存的输入 token。
// Entry.InputTokens 始终保存未缓存输入：Kiro 的 uncachedInputTokens 即此语义，
// 网关估算时也会先把缓存读写从总输入中扣除。
func (e *Entry) UncachedInputTokens() int {
	return max(0, e.InputTokens)
}

// TotalInputTokens 返回包含缓存命中/写入的总输入 token。
func (e *Entry) TotalInputTokens() int {
	return max(0, e.InputTokens+e.CacheReadTokens+e.CacheWriteTokens)
}

// EstimateTokens 是本地 token 估算：ASCII 约 4 字符/token，非 ASCII 约 1 字符/token。
// Kiro 上游不返回 tokenUsage 时使用。
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	ascii, nonASCII := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			nonASCII++
		}
	}
	n := ascii/4 + nonASCII
	if n < 1 {
		n = 1
	}
	return n
}

func (e *Entry) SetInputEstimate(body []byte) {
	if e.InputTokens == 0 && len(body) > 0 {
		e.InputTokens = EstimateTokens(string(body))
		e.TokensEstimated = true
	}
}

func (e *Entry) SetOutputEstimate(text string) {
	if e.OutputTokens == 0 && text != "" {
		e.OutputTokens = EstimateTokens(text)
		e.TokensEstimated = true
	}
}

func (e *Entry) SetCredits(c float64) {
	if c > 0 {
		e.Credits = c
	}
}

func (e *Entry) MarkFirstToken() {
	if e.firstToken.IsZero() {
		e.firstToken = time.Now()
	}
}

func (e *Entry) MarkBodyEnd() {
	e.bodyEnd = time.Now()
}

func (e *Entry) SetAttempts(attempts []Attempt) {
	e.Attempts = attempts
	if len(attempts) > 0 {
		last := attempts[len(attempts)-1]
		e.AccountID = last.AccountID
		e.AccountMail = last.Email
	}
}

// Finish 结算耗时、状态与重试分类。
func (e *Entry) Finish(status int, errMsg string) {
	e.finishedAt = time.Now()
	if status > 0 {
		e.HTTPStatus = status
	}
	e.Error = errMsg
	e.Success = status >= 200 && status < 400 && errMsg == ""

	if e.firstToken.IsZero() {
		e.firstToken = e.started
	}
	if e.bodyEnd.IsZero() {
		e.bodyEnd = e.finishedAt
	}
	e.FirstTokenMs = e.firstToken.Sub(e.started).Milliseconds()
	e.BodyMs = e.bodyEnd.Sub(e.firstToken).Milliseconds()
	e.TotalMs = e.finishedAt.Sub(e.started).Milliseconds()
	if e.BodyMs < 0 {
		e.BodyMs = 0
	}
	if e.TotalTokens == 0 {
		e.TotalTokens = e.InputTokens + e.CacheReadTokens + e.CacheWriteTokens + e.OutputTokens
	}
	genMs := e.BodyMs
	if genMs <= 0 {
		genMs = e.TotalMs
	}
	if genMs > 0 && e.OutputTokens > 0 {
		e.SpeedTPS = float64(e.OutputTokens) / (float64(genMs) / 1000)
	}

	seenRetry := map[int]bool{}
	seenNoRetry := map[int]bool{}
	for _, a := range e.Attempts {
		if a.Status == 0 || a.Status == 200 {
			continue
		}
		if a.Retried {
			if !seenRetry[a.Status] {
				seenRetry[a.Status] = true
				e.RetryCodes = append(e.RetryCodes, a.Status)
			}
			if a.Error != "" {
				e.RetryErrors = append(e.RetryErrors, a.Error)
			}
		} else if !seenNoRetry[a.Status] {
			seenNoRetry[a.Status] = true
			e.NoRetryCodes = append(e.NoRetryCodes, a.Status)
		}
	}
}

// Preview 返回用于列表的精简副本（截短请求/响应体）。
func (e *Entry) Preview(bodyLimit int) Entry {
	c := *e
	if bodyLimit <= 0 {
		bodyLimit = 2048
	}
	if len(c.RequestBody) > bodyLimit {
		c.RequestBody = c.RequestBody[:bodyLimit] + "\n…(truncated)"
	}
	if len(c.ResponseBody) > bodyLimit {
		c.ResponseBody = c.ResponseBody[:bodyLimit] + "\n…(truncated)"
	}
	return c
}

// Stats 是最近一分钟的流量指标。
type Stats struct {
	RPM              int     `json:"rpm"`
	TPM              int     `json:"tpm"`
	CacheHitRate     float64 `json:"cache_hit_rate"`
	CacheTracked     bool    `json:"cache_tracked"`
	SuccessRate      float64 `json:"success_rate"`
	Requests         int     `json:"requests"`
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
}

// Filter 是日志查询条件。
type Filter struct {
	Q        string
	Model    string
	Account  string
	Protocol string
	Status   string
	Stream   *bool
	Codes    []int
	Errors   []string
	Since    *time.Time
}

func (f Filter) match(e *Entry) bool {
	if f.Since != nil && e.Time.Before(*f.Since) {
		return false
	}
	if f.Protocol != "" && e.Protocol != f.Protocol {
		return false
	}
	if f.Stream != nil && e.Stream != *f.Stream {
		return false
	}
	if f.Status == "success" && !e.Success {
		return false
	}
	if f.Status == "error" && e.Success {
		return false
	}
	if f.Model != "" && !containsFold(e.Model, f.Model) {
		return false
	}
	if f.Account != "" && !containsFold(e.AccountID, f.Account) && !containsFold(e.AccountMail, f.Account) {
		return false
	}
	if len(f.Codes) > 0 && !matchesCodes(e, f.Codes) {
		return false
	}
	if len(f.Errors) > 0 && !matchesErrors(e, f.Errors) {
		return false
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		ok := containsFold(e.Model, q) || containsFold(e.AccountID, q) ||
			containsFold(e.AccountMail, q) || containsFold(e.Error, q) ||
			containsFold(e.RequestBody, q) || containsFold(e.ResponseBody, q)
		if !ok {
			for _, a := range e.Attempts {
				if containsFold(a.Error, q) {
					ok = true
					break
				}
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func matchesCodes(e *Entry, codes []int) bool {
	for _, c := range codes {
		if e.HTTPStatus == c {
			return true
		}
		for _, a := range e.Attempts {
			if a.Status == c {
				return true
			}
		}
	}
	return false
}

func matchesErrors(e *Entry, keywords []string) bool {
	check := func(s string) bool {
		for _, k := range keywords {
			if k != "" && containsFold(s, k) {
				return true
			}
		}
		return false
	}
	if check(e.Error) {
		return true
	}
	for _, a := range e.Attempts {
		if check(a.Error) {
			return true
		}
	}
	for _, r := range e.RetryErrors {
		if check(r) {
			return true
		}
	}
	return false
}

// Sink 是使用日志的持久化后端（PostgreSQL 等）。
type Sink interface {
	Load(limit int) ([][]byte, error)
	Append(row []byte) error
	Clear() error
	Close() error
}

// Store 是日志环形缓冲区。
type Store struct {
	mu        sync.RWMutex
	entries   []*Entry
	max       int
	bodyLimit int

	fileMu   sync.Mutex
	path     string
	file     *os.File
	fileSize int64
	maxBytes int64
	sink     Sink
}

func NewStore(max, bodyLimit int) *Store {
	if max <= 0 {
		max = 2000
	}
	if bodyLimit <= 0 {
		bodyLimit = defaultBodyLimit
	}
	return &Store{max: max, bodyLimit: bodyLimit}
}

func (s *Store) BodyLimit() int { return s.bodyLimit }

// EnablePersistence 加载历史日志并以追加方式写入 JSONL 文件。
// 文件超过 maxMB 时轮转为 path+".1"（只保留一份旧文件）。
func (s *Store) EnablePersistence(path string, maxMB int) error {
	if path == "" {
		return nil
	}
	if maxMB <= 0 {
		maxMB = 64
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	s.path = path
	s.maxBytes = int64(maxMB) << 20
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	s.loadFile(path + ".1")
	s.loadFile(path)
	s.mu.Lock()
	if len(s.entries) > s.max {
		s.entries = s.entries[len(s.entries)-s.max:]
	}
	s.mu.Unlock()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	s.file = f
	if st, err := f.Stat(); err == nil {
		s.fileSize = st.Size()
	}
	return nil
}

func (s *Store) loadFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil || e.ID == "" {
			continue
		}
		s.mu.Lock()
		s.entries = append(s.entries, &e)
		s.mu.Unlock()
	}
}

// EnableSink 从持久化后端（如 PostgreSQL）加载最近日志，后续写入该后端。
func (s *Store) EnableSink(sink Sink) error {
	rows, err := sink.Load(s.max)
	if err != nil {
		return err
	}
	s.mu.Lock()
	start := 0
	if len(s.entries)+len(rows) > s.max {
		start = len(rows) - (s.max - len(s.entries))
		if start < 0 {
			start = 0
		}
	}
	for _, raw := range rows[start:] {
		var e Entry
		if json.Unmarshal(raw, &e) == nil && e.ID != "" {
			s.entries = append(s.entries, &e)
		}
	}
	if len(s.entries) > s.max {
		s.entries = s.entries[len(s.entries)-s.max:]
	}
	s.mu.Unlock()

	s.fileMu.Lock()
	s.sink = sink
	s.fileMu.Unlock()
	return nil
}

// Close 刷新并关闭日志文件/持久化后端。
func (s *Store) Close() error {
	s.fileMu.Lock()
	if s.sink != nil {
		sink := s.sink
		s.sink = nil
		s.fileMu.Unlock()
		return sink.Close()
	}
	if s.file == nil {
		s.fileMu.Unlock()
		return nil
	}
	err := s.file.Sync()
	cerr := s.file.Close()
	s.file = nil
	s.fileMu.Unlock()
	if err != nil {
		return err
	}
	return cerr
}

// Add 写入内存环形缓冲，并追加到磁盘日志。
func (s *Store) Add(e *Entry) {
	if e == nil {
		return
	}
	s.mu.Lock()
	s.entries = append(s.entries, e)
	if len(s.entries) > s.max {
		s.entries = s.entries[len(s.entries)-s.max:]
	}
	s.mu.Unlock()

	s.fileMu.Lock()
	sink := s.sink
	s.fileMu.Unlock()
	if sink != nil {
		if data, err := json.Marshal(e); err == nil {
			_ = sink.Append(data)
		}
		return
	}
	s.appendToFile(e)
}

func (s *Store) appendToFile(e *Entry) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.file == nil {
		return
	}
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if s.maxBytes > 0 && s.fileSize > 0 && s.fileSize+int64(len(data)) > s.maxBytes {
		s.rotateLocked()
	}
	if s.file == nil {
		return
	}
	if _, err := s.file.Write(data); err != nil {
		log.Printf(`{"level":"warn","msg":"usage log write failed","error":%q}`, err.Error())
		return
	}
	s.fileSize += int64(len(data))
}

func (s *Store) rotateLocked() {
	if s.file == nil {
		return
	}
	_ = s.file.Sync()
	_ = s.file.Close()
	_ = os.Remove(s.path + ".1")
	_ = os.Rename(s.path, s.path+".1")
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		s.file = nil
		log.Printf(`{"level":"warn","msg":"usage log rotate failed","error":%q}`, err.Error())
		return
	}
	s.file = f
	s.fileSize = 0
}

// Query 返回按时间倒序排列的日志，以及过滤后的总数。
func (s *Store) Query(f Filter, limit, offset int) ([]Entry, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var matched []*Entry
	for i := len(s.entries) - 1; i >= 0; i-- {
		if f.match(s.entries[i]) {
			matched = append(matched, s.entries[i])
		}
	}
	total := len(matched)
	if offset >= total {
		return []Entry{}, total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := make([]Entry, 0, end-offset)
	for _, e := range matched[offset:end] {
		out = append(out, e.Preview(2048))
	}
	return out, total
}

func (s *Store) Get(id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.entries) - 1; i >= 0; i-- {
		if s.entries[i].ID == id {
			return *s.entries[i], true
		}
	}
	return Entry{}, false
}

func (s *Store) Clear() int {
	s.mu.Lock()
	n := len(s.entries)
	s.entries = nil
	s.mu.Unlock()

	s.fileMu.Lock()
	sink := s.sink
	s.fileMu.Unlock()
	if sink != nil {
		if err := sink.Clear(); err != nil {
			log.Printf(`{"level":"warn","msg":"usage log clear failed","error":%q}`, err.Error())
		}
	}
	return n
}

func (s *Store) Stats() Stats {
	cutoff := time.Now().Add(-time.Minute)
	s.mu.RLock()
	defer s.mu.RUnlock()

	var st Stats
	success := 0
	tpm := 0
	for i := len(s.entries) - 1; i >= 0; i-- {
		e := s.entries[i]
		if e.Time.Before(cutoff) {
			break
		}
		st.Requests++
		if e.Success {
			success++
		}
		st.InputTokens += e.UncachedInputTokens()
		st.OutputTokens += e.OutputTokens
		st.CacheReadTokens += e.CacheReadTokens
		st.CacheWriteTokens += e.CacheWriteTokens
		if e.CacheReadTokens > 0 || e.CacheWriteTokens > 0 {
			st.CacheTracked = true
		}
		total := e.TotalTokens
		if total == 0 {
			total = e.TotalInputTokens() + e.OutputTokens
		}
		tpm += total
	}
	st.RPM = st.Requests
	st.TPM = tpm
	if st.Requests > 0 {
		st.SuccessRate = float64(success) / float64(st.Requests)
	}
	denom := st.InputTokens + st.CacheReadTokens + st.CacheWriteTokens
	if denom > 0 {
		st.CacheHitRate = float64(st.CacheReadTokens) / float64(denom)
	}
	return st
}
