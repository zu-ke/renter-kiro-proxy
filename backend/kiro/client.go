package kiro

import (
	"bytes"
	"context"
	cryptoRand "crypto/rand"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"time"

	xproxy "golang.org/x/net/proxy"
)

const amzTarget = "AmazonCodeWhispererStreamingService.GenerateAssistantResponse"

// User-Agent 模拟 kiro-cli 2.10.0（与开源实现 kirocc 抓包一致）
const (
	userAgentValue    = "aws-sdk-rust/1.3.15 ua/2.1 api/codewhispererstreaming/0.1.17593 os/macos lang/rust/1.92.0 md/appVersion-2.10.0 app/AmazonQ-For-CLI"
	amzUserAgentValue = "aws-sdk-rust/1.3.15 ua/2.1 api/codewhispererstreaming/0.1.17593 os/macos lang/rust/1.92.0 m/F app/AmazonQ-For-CLI"
)

// Client is a per-account HTTP client for the Kiro upstream.
type Client struct {
	httpClient  *http.Client
	accessToken string
	region      string
	machineID   string
}

// NewClient 创建账号客户端。proxyURL 支持 http://、https://、socks5://、socks5h://，
// 为空表示直连。
func NewClient(machineID, kiroVersion, region, proxyURL string) *Client {
	transport := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if proxyURL != "" {
		if u, err := url.Parse(proxyURL); err == nil {
			switch u.Scheme {
			case "http", "https":
				transport.Proxy = http.ProxyURL(u)
			case "socks5", "socks5h":
				var auth *xproxy.Auth
				if u.User != nil {
					pw, _ := u.User.Password()
					auth = &xproxy.Auth{User: u.User.Username(), Password: pw}
				}
				dialer, derr := xproxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{
					Timeout:   15 * time.Second,
					KeepAlive: 30 * time.Second,
				})
				if derr == nil {
					transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
						if cd, ok := dialer.(xproxy.ContextDialer); ok {
							return cd.DialContext(ctx, network, addr)
						}
						return dialer.Dial(network, addr)
					}
				}
			}
		}
	}
	if region == "" {
		region = "us-east-1"
	}
	return &Client{
		httpClient: &http.Client{Transport: transport},
		region:     region,
		machineID:  machineID,
	}
}

// TestProxy 通过给定代理拨号 runtime 主机，用于诊断。
func TestProxy(proxyURL, region string) error {
	if proxyURL == "" {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("runtime.%s.kiro.dev:443", region), 10*time.Second)
		if err != nil {
			return err
		}
		return conn.Close()
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return fmt.Errorf("代理地址无效: %w", err)
	}
	addr := fmt.Sprintf("runtime.%s.kiro.dev:443", region)
	switch u.Scheme {
	case "http", "https":
		conn, err := net.DialTimeout("tcp", u.Host, 10*time.Second)
		if err != nil {
			return err
		}
		return conn.Close()
	case "socks5", "socks5h":
		var auth *xproxy.Auth
		if u.User != nil {
			pw, _ := u.User.Password()
			auth = &xproxy.Auth{User: u.User.Username(), Password: pw}
		}
		dialer, err := xproxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 10 * time.Second})
		if err != nil {
			return err
		}
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return err
		}
		return conn.Close()
	default:
		return fmt.Errorf("不支持的代理协议: %s", u.Scheme)
	}
}

// SetAccessToken updates the bearer token used for requests.
func (c *Client) SetAccessToken(token string) {
	c.accessToken = token
}

// SetRegion updates the endpoint region (e.g. after profile sync).
func (c *Client) SetRegion(region string) {
	if region != "" {
		c.region = region
	}
}

func jitterSleep(minMs, maxMs int) {
	time.Sleep(time.Duration(minMs+rand.Intn(maxMs-minMs+1)) * time.Millisecond)
}

func newUUID() string {
	var b [16]byte
	if _, err := cryptoRand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// UpstreamError 是 Kiro 上游返回的非 200 错误。
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("kiro upstream status %d: %s", e.Status, e.Body)
	}
	return fmt.Sprintf("kiro upstream status %d", e.Status)
}

// SendRequest sends one JSON payload to the Kiro runtime endpoint and returns
// the raw HTTP response (event stream body). The caller owns the response body.
func (c *Client) SendRequest(ctx context.Context, payload []byte) (*http.Response, error) {
	// 仅保留极小抖动打散同刻并发，不再为每个请求固定等待 50–200ms，
	// 这是首字延迟的主要来源之一。
	jitterSleep(0, 15)

	endpoint := fmt.Sprintf("https://runtime.%s.kiro.dev/", c.region)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Amz-Target", amzTarget)
	req.Header.Set("User-Agent", userAgentValue)
	req.Header.Set("x-amz-user-agent", amzUserAgentValue)
	req.Header.Set("x-amzn-codewhisperer-optout", "false")
	req.Header.Set("amz-sdk-invocation-id", newUUID())
	req.Header.Set("amz-sdk-request", "attempt=1; max=3")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		resp.Body.Close()
		var msg string
		if len(body) > 0 {
			msg = string(body)
		}
		return nil, &UpstreamError{Status: resp.StatusCode, Body: msg}
	}
	return resp, nil
}
