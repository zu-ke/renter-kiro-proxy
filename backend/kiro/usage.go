package kiro

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const usageTarget = "AmazonCodeWhispererService.GetUsageLimits"

// UsageLimit 是 GetUsageLimits 返回的一条额度明细。
type UsageLimit struct {
	DisplayName  string  `json:"displayName"`
	ResourceType string  `json:"resourceType"`
	Unit         string  `json:"unit"`
	UsageLimit   float64 `json:"usageLimit"`
	CurrentUsage float64 `json:"currentUsage"`
	OverageCap   float64 `json:"overageCap"`
	OverageRate  float64 `json:"overageRate"`
}

// UsageLimits 是账号的实时额度快照。
type UsageLimits struct {
	NextDateReset      float64      `json:"nextDateReset"`
	UsageBreakdownList []UsageLimit `json:"usageBreakdownList"`
}

// GetUsageLimits 实时拉取账号额度（Kiro 控制面 API）。
func GetUsageLimits(ctx context.Context, token, region, profileArn string) (*UsageLimits, error) {
	if token == "" || region == "" || profileArn == "" {
		return nil, fmt.Errorf("missing credentials for usage limits")
	}
	body, _ := json.Marshal(map[string]string{
		"origin":     originKiroCLI,
		"profileArn": profileArn,
	})
	endpoint := fmt.Sprintf("https://management.%s.kiro.dev/", region)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Amz-Target", usageTarget)
	req.Header.Set("User-Agent", userAgentValue)
	req.Header.Set("x-amz-user-agent", amzUserAgentValue)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("usage limits status %d: %s", resp.StatusCode, string(data[:min(len(data), 300)]))
	}
	var out UsageLimits
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
