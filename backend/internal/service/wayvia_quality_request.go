package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/tidwall/gjson"
)

const (
	qualityMaxOutput = 256 << 10
	qualityMaxStream = 4 << 20
)

type qualityReply struct {
	output string
	usage  json.RawMessage
}

type qualityFailure struct{ kind, description string }

func (e qualityFailure) Error() string { return e.description }

func qualityRequestError(ctx context.Context, err error) (string, string) {
	var detail qualityFailure
	var network net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return "cancelled", "检测已取消或服务已停止"
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout", "等待上游返回超时"
	case errors.As(err, &detail):
		return detail.kind, detail.description
	default:
		return "network", "上游网络或代理请求失败"
	}
}

func (s *WayviaQualityService) requestQuality(ctx context.Context, a *Account, r *qualityJob) (qualityReply, error) {
	oauth := a.Type == AccountTypeOAuth
	chat := false
	url := chatgptCodexAPIURL
	token := a.GetOpenAIAccessToken()
	if !oauth {
		base := a.GetOpenAIBaseURL()
		if base == "" {
			base = "https://api.openai.com"
		}
		base, err := s.tester.validateUpstreamBaseURL(base)
		if err != nil {
			return qualityReply{}, qualityFailure{"configuration", "账号的上游地址无效"}
		}
		token = a.GetOpenAIProtocolAPIKey()
		chat = !openai_compat.ShouldUseResponsesAPI(a.Extra)
		url = buildOpenAIResponsesURLForPlatform(a.Platform, base)
		if chat {
			url = buildOpenAIChatCompletionsURL(base)
		}
	}
	if token == "" {
		return qualityReply{}, qualityFailure{"auth", "账号缺少可用访问凭据"}
	}
	payload := createOpenAITestPayload(r.upstreamModel, oauth, r.question.Prompt)
	if chat {
		payload = createOpenAIChatCompletionsTestPayload(r.upstreamModel, r.question.Prompt)
		if strings.TrimSpace(r.question.Instructions) != "" {
			payload["messages"] = []map[string]any{
				{"role": "system", "content": r.question.Instructions},
				{"role": "user", "content": r.question.Prompt},
			}
		}
		if r.effort != "" {
			payload["reasoning_effort"] = r.effort
		}
	} else {
		payload["instructions"] = r.question.Instructions
		if strings.TrimSpace(r.question.Instructions) == "" {
			payload["instructions"] = "Follow the user's instructions and answer the question."
		}
		if r.effort != "" {
			payload["reasoning"] = map[string]string{"effort": r.effort}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return qualityReply{}, err
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return qualityReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if oauth {
		req.Host = "chatgpt.com"
		req.Header.Set("OpenAI-Beta", "responses=experimental")
		canonical := resolveCodexOutboundIdentity("")
		req.Header.Set("Originator", canonical.originator)
		req.Header.Set("User-Agent", canonical.userAgent)
		setOpenAIChatGPTAccountHeaders(req.Header, a)
		enforceCodexIdentityHeadersWithUA(req.Header, a.GetOpenAIUserAgent())
	} else if chat {
		applyOpenCodeUpstreamUserAgent(a, url, req.Header)
	} else {
		applyOpenAICodexProbeHeaders(req.Header)
	}
	a.ApplyHeaderOverrides(req.Context(), req.Header)
	proxy := ""
	if a.ProxyID != nil && a.Proxy != nil {
		proxy = a.Proxy.URL()
	}
	// Make the last durable state transition immediately before using the existing transport.
	if _, err := s.authorizeQualitySend(ctx, r); err != nil {
		if errors.Is(err, qualityMissing) || errors.Is(err, qualityQuestionsUnavailable) {
			return qualityReply{}, qualityFailure{"cancelled", "账号、题目或定时设置已变更，检测取消"}
		}
		return qualityReply{}, qualityFailure{"storage", "无法确认检测任务状态"}
	}
	resp, err := s.tester.doOpenAIAccountTestUpstream(req, proxy, a, true)
	if err != nil {
		return qualityReply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		kind := "upstream"
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			kind = "auth"
		case http.StatusTooManyRequests:
			kind = "rate_limit"
		case http.StatusGatewayTimeout, http.StatusRequestTimeout:
			kind = "timeout"
		}
		return qualityReply{}, qualityFailure{kind, fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)}
	}
	return readQualityReply(resp.Body, chat, strings.Contains(resp.Header.Get("Content-Type"), "application/json"))
}

func qualityUsage(data gjson.Result) json.RawMessage {
	usage := map[string]int64{}
	for _, key := range []string{"input_tokens", "output_tokens", "total_tokens", "prompt_tokens", "completion_tokens",
		"output_tokens_details.reasoning_tokens", "completion_tokens_details.reasoning_tokens", "input_tokens_details.cached_tokens", "prompt_tokens_details.cached_tokens"} {
		value := data.Get(key)
		if value.Type == gjson.Number && value.Int() >= 0 {
			usage[key] = value.Int()
		}
	}
	if len(usage) == 0 {
		return nil
	}
	b, _ := json.Marshal(usage)
	return b
}

func readQualityReply(body io.Reader, chat, jsonBody bool) (reply qualityReply, err error) {
	var text strings.Builder
	var capped bool
	appendText := func(value string) {
		room := qualityMaxOutput - text.Len()
		if len(value) > room {
			capped = true
			value = value[:room]
		}
		text.WriteString(value)
	}
	limit := &io.LimitedReader{R: body, N: qualityMaxStream + 1}
	truncated := qualityFailure{"truncated", "返回内容超过保存限制或未完整结束，无法判定"}
	incomplete := qualityFailure{"incomplete", "上游未返回可用的完整回答"}
	defer func() {
		reply.output = text.String()
		if capped || limit.N == 0 {
			err = truncated
		}
	}()
	var complete, stopped bool
	consume := func(data gjson.Result, stream bool) error {
		if e := data.Get("error"); e.Exists() && e.Type != gjson.Null {
			return qualityFailure{"upstream", "上游报告执行失败"}
		}
		if chat {
			if usage := qualityUsage(data.Get("usage")); usage != nil {
				reply.usage = usage
			}
			for _, choice := range data.Get("choices").Array() {
				if choice.Get("index").Int() != 0 {
					continue
				}
				if stream {
					appendText(choice.Get("delta.content").String())
				} else {
					appendText(choice.Get("message.content").String())
				}
				switch choice.Get("finish_reason").String() {
				case "stop":
					stopped = true
				case "length":
					return truncated
				case "":
				default:
					return incomplete
				}
			}
			return nil
		}
		event := data.Get("type").String()
		switch event {
		case "response.output_text.delta":
			appendText(data.Get("delta").String())
		case "response.incomplete":
			return truncated
		case "response.failed", "error":
			return qualityFailure{"upstream", "上游报告执行失败"}
		case "response.completed", "response.done", "":
			if stream && event == "" {
				return nil
			}
			response := data
			if stream {
				response = data.Get("response")
			}
			if response.Get("status").String() == "incomplete" {
				return truncated
			}
			if status := response.Get("status").String(); status != "" && status != "completed" {
				return incomplete
			}
			if e := response.Get("error"); e.Exists() && e.Type != gjson.Null {
				return incomplete
			}
			reply.usage = qualityUsage(response.Get("usage"))
			if text.Len() == 0 {
				for _, item := range response.Get("output").Array() {
					for _, content := range item.Get("content").Array() {
						if content.Get("type").String() == "output_text" {
							appendText(content.Get("text").String())
						}
					}
				}
			}
			complete = true
		}
		return nil
	}
	if jsonBody {
		b, err := io.ReadAll(limit)
		if err != nil {
			return reply, err
		}
		if !gjson.ValidBytes(b) {
			return reply, incomplete
		}
		if err := consume(gjson.ParseBytes(b), false); err != nil {
			return reply, err
		}
		complete = complete || chat && stopped
	} else {
		scanner := bufio.NewScanner(limit)
		scanner.Buffer(make([]byte, 16<<10), qualityMaxStream+2)
		for scanner.Scan() {
			line, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), "data:")
			if !ok {
				continue
			}
			line = strings.TrimSpace(line)
			if line == "[DONE]" {
				complete = complete || chat && stopped
				break
			}
			if !gjson.Valid(line) {
				return reply, incomplete
			}
			if err := consume(gjson.Parse(line), true); err != nil {
				return reply, err
			}
			if complete || capped {
				break
			}
		}
		if scanner.Err() != nil {
			return reply, scanner.Err()
		}
		complete = complete || chat && stopped
	}
	if !complete || strings.TrimSpace(text.String()) == "" {
		return reply, incomplete
	}
	return reply, nil
}
