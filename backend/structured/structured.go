package structured

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"renter-kiro-proxy/kiro"
)

// Spec 描述一次请求的结构化输出契约。
// Schema 为空时表示只要求一个合法 JSON 对象（json_object）。
type Spec struct {
	Name       string
	Schema     json.RawMessage
	ObjectOnly bool
	Source     string
}

// FromAnthropic 识别 Anthropic 的 output_format / output_config.format。
func FromAnthropic(req *kiro.AnthropicRequest) *Spec {
	format := req.OutputFormat
	if format == nil && req.OutputConfig != nil {
		format = req.OutputConfig.Format
	}
	if format == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(format.Type)) {
	case "json_schema":
		if len(format.Schema) == 0 || string(format.Schema) == "null" {
			return nil
		}
		return &Spec{Name: format.Name, Schema: format.Schema, Source: "anthropic.output_format"}
	case "json_object":
		return &Spec{ObjectOnly: true, Source: "anthropic.output_format"}
	}
	return nil
}

// FromOpenAI 识别 OpenAI 的 response_format。
func FromOpenAI(req *kiro.OpenAIChatRequest) *Spec {
	if len(req.ResponseFormat) == 0 || string(req.ResponseFormat) == "null" {
		return nil
	}
	var rf struct {
		Type       string `json:"type"`
		JSONSchema *struct {
			Name   string          `json:"name"`
			Strict bool            `json:"strict"`
			Schema json.RawMessage `json:"schema"`
		} `json:"json_schema"`
	}
	if err := json.Unmarshal(req.ResponseFormat, &rf); err != nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(rf.Type)) {
	case "json_schema":
		if rf.JSONSchema == nil || len(rf.JSONSchema.Schema) == 0 || string(rf.JSONSchema.Schema) == "null" {
			return nil
		}
		name := rf.JSONSchema.Name
		if name == "" {
			name = "response"
		}
		return &Spec{Name: name, Schema: rf.JSONSchema.Schema, Source: "openai.response_format"}
	case "json_object":
		return &Spec{ObjectOnly: true, Source: "openai.response_format"}
	}
	return nil
}

// FromGemini 识别 Gemini 的 responseSchema / responseMimeType。
func FromGemini(req *kiro.GeminiRequest) *Spec {
	if req.GenerationConfig == nil {
		return nil
	}
	cfg := req.GenerationConfig
	if len(cfg.ResponseSchema) > 0 && string(cfg.ResponseSchema) != "null" {
		return &Spec{Schema: normalizeGeminiSchema(cfg.ResponseSchema), Source: "gemini.responseSchema"}
	}
	if strings.EqualFold(strings.TrimSpace(cfg.ResponseMimeType), "application/json") {
		return &Spec{ObjectOnly: true, Source: "gemini.responseMimeType"}
	}
	return nil
}

// Apply 在 system 末尾追加稳定的 JSON 输出约束，并预先校验 schema。
func (s *Spec) Apply(req *kiro.AnthropicRequest) error {
	if s == nil {
		return nil
	}
	if s.Schema != nil && !s.ObjectOnly {
		if _, err := compile(s.Schema); err != nil {
			return fmt.Errorf("invalid JSON schema: %w", err)
		}
	}
	instruction := s.instruction()
	if req.System == "" {
		req.System = instruction
	} else {
		req.System += "\n\n" + instruction
	}
	return nil
}

func (s *Spec) instruction() string {
	var sb strings.Builder
	sb.WriteString("[Structured output contract]\n")
	if s.ObjectOnly || s.Schema == nil {
		sb.WriteString("Return exactly one valid JSON object and nothing else. The top-level value must be an object, not a number, string, or array. If the answer is a single value, wrap it in an object such as {\"answer\": ...}. ")
	} else {
		sb.WriteString("Return exactly one JSON value and nothing else. ")
	}
	sb.WriteString("Do not use Markdown code fences. Do not add explanations, preface, or trailing text.\n")
	if s.Schema != nil && !s.ObjectOnly {
		var compact bytes.Buffer
		if err := json.Compact(&compact, s.Schema); err == nil {
			sb.WriteString("The JSON must validate against this JSON Schema:\n")
			sb.Write(compact.Bytes())
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// Normalize 从模型输出中提取第一个完整 JSON 值，兼容代码块和前后说明。
func Normalize(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("empty output")
	}
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		if j := strings.LastIndex(s, "```"); j >= 0 {
			s = s[:j]
		}
		s = strings.TrimSpace(s)
	}
	// 有些模型会把 JSON 再包一层字符串，先尝试解码。
	if strings.HasPrefix(s, `"`) {
		var inner string
		if err := json.Unmarshal([]byte(s), &inner); err == nil {
			if nested, nerr := Normalize(inner); nerr == nil {
				return nested, nil
			}
		}
	}
	if json.Valid([]byte(s)) {
		return compactJSON([]byte(s))
	}

	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return nil, fmt.Errorf("no JSON value found in output")
	}
	dec := json.NewDecoder(strings.NewReader(s[start:]))
	dec.UseNumber()
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid JSON output: %w", err)
	}
	value = bytes.TrimSpace(value)

	// 有些模型会把 JSON 再包一层字符串。
	if len(value) > 0 && value[0] == '"' {
		var inner string
		if err := json.Unmarshal(value, &inner); err == nil {
			if nested, nerr := Normalize(inner); nerr == nil {
				return nested, nil
			}
		}
	}
	return compactJSON(value)
}

func compactJSON(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		return nil, fmt.Errorf("invalid JSON output: %w", err)
	}
	return buf.Bytes(), nil
}

var (
	schemaMu    sync.Mutex
	schemaCache = map[string]*jsonschema.Schema{}
)

const maxCachedSchemas = 256

func compile(schema json.RawMessage) (*jsonschema.Schema, error) {
	sum := sha256.Sum256(schema)
	key := hex.EncodeToString(sum[:])
	schemaMu.Lock()
	if cached, ok := schemaCache[key]; ok {
		schemaMu.Unlock()
		return cached, nil
	}
	schemaMu.Unlock()

	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("schema.json", bytes.NewReader(schema)); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile("schema.json")
	if err != nil {
		return nil, err
	}
	schemaMu.Lock()
	if len(schemaCache) >= maxCachedSchemas {
		schemaCache = map[string]*jsonschema.Schema{}
	}
	schemaCache[key] = compiled
	schemaMu.Unlock()
	return compiled, nil
}

// normalizeGeminiSchema 把 Gemini/OpenAPI 风格的大写类型（OBJECT/STRING/...）
// 转成标准 JSON Schema 的小写类型，便于本地校验。
func normalizeGeminiSchema(raw json.RawMessage) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	normalized := lowercaseSchemaTypes(v)
	out, err := json.Marshal(normalized)
	if err != nil {
		return raw
	}
	return out
}

func lowercaseSchemaTypes(v interface{}) interface{} {
	switch node := v.(type) {
	case map[string]interface{}:
		for k, child := range node {
			if k == "type" {
				switch t := child.(type) {
				case string:
					node[k] = strings.ToLower(t)
				case []interface{}:
					for i, item := range t {
						if s, ok := item.(string); ok {
							t[i] = strings.ToLower(s)
						}
					}
				}
				continue
			}
			node[k] = lowercaseSchemaTypes(child)
		}
		return node
	case []interface{}:
		for i, item := range node {
			node[i] = lowercaseSchemaTypes(item)
		}
		return node
	default:
		return v
	}
}

// Validate 用原始 schema 校验提取出的 JSON。
func (s *Spec) Validate(data []byte) error {
	if s == nil {
		return nil
	}
	if s.ObjectOnly {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil {
			return fmt.Errorf("output is not a JSON object: %w", err)
		}
		if obj == nil {
			return fmt.Errorf("output is not a JSON object")
		}
		return nil
	}
	if s.Schema == nil {
		return nil
	}
	compiled, err := compile(s.Schema)
	if err != nil {
		return fmt.Errorf("invalid JSON schema: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value interface{}
	if err := dec.Decode(&value); err != nil {
		return fmt.Errorf("invalid JSON output: %w", err)
	}
	if err := compiled.Validate(value); err != nil {
		return fmt.Errorf("output does not match schema: %w", err)
	}
	return nil
}
