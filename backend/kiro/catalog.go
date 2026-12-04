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

const catalogTarget = "AmazonCodeWhispererService.ListAvailableModels"

// CatalogModel 是 ListAvailableModels 返回的一个模型。
type CatalogModel struct {
	ID              string   `json:"id"`
	MaxInputTokens  int      `json:"max_input_tokens"`
	MaxOutputTokens int      `json:"max_output_tokens"`
	RateMultiplier  float64  `json:"rate_multiplier"` // 每次调用消耗的 Credit 倍率
	RateUnit        string   `json:"rate_unit"`
	InputTypes      []string `json:"input_types,omitempty"`
}

// ListModels 实时拉取当前账号可用的模型目录（Kiro 控制面 API）。
func ListModels(ctx context.Context, token, region, profileArn string) ([]CatalogModel, error) {
	if token == "" || region == "" || profileArn == "" {
		return nil, fmt.Errorf("missing credentials for model catalog")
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
	req.Header.Set("X-Amz-Target", catalogTarget)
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
		return nil, fmt.Errorf("model catalog status %d: %s", resp.StatusCode, string(data[:min(len(data), 300)]))
	}

	var parsed struct {
		Models []struct {
			ModelID             string   `json:"modelId"`
			RateMultiplier      float64  `json:"rateMultiplier"`
			RateUnit            string   `json:"rateUnit"`
			SupportedInputTypes []string `json:"supportedInputTypes"`
			TokenLimits         struct {
				MaxInputTokens  int `json:"maxInputTokens"`
				MaxOutputTokens int `json:"maxOutputTokens"`
			} `json:"tokenLimits"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	out := make([]CatalogModel, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if m.ModelID == "" {
			continue
		}
		out = append(out, CatalogModel{
			ID:              m.ModelID,
			MaxInputTokens:  m.TokenLimits.MaxInputTokens,
			MaxOutputTokens: m.TokenLimits.MaxOutputTokens,
			RateMultiplier:  m.RateMultiplier,
			RateUnit:        m.RateUnit,
			InputTypes:      m.SupportedInputTypes,
		})
	}
	return out, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
