package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
)

type ErrorKind string

const (
	InvalidKey          ErrorKind = "invalid_key"
	RateLimited         ErrorKind = "rate_limited"
	InsufficientBalance ErrorKind = "insufficient_balance"
	Timeout             ErrorKind = "timeout"
	ConnectionFailed    ErrorKind = "connection_failed"
	ModelNotFound       ErrorKind = "model_not_found"
	Canceled            ErrorKind = "canceled"
	Other               ErrorKind = "other"
)

// Error keeps the HTTP status when a response arrived, including for SSE errors.
type Error struct {
	Kind       ErrorKind
	StatusCode int
	cause      error
}

// UserMessage returns a fixed message so vendor bodies and URLs stay private.
func (e *Error) UserMessage() string {
	switch e.Kind {
	case InvalidKey:
		return "API Key 无效或权限不足，去设置 → AI 里检查一下。"
	case RateLimited:
		return "请求太频繁或已达到用量上限，请稍后再试。"
	case InsufficientBalance:
		return "API 余额不足或已达到消费上限，请到服务商后台检查账单。"
	case Timeout:
		return "AI 服务响应超时，请稍后再试。"
	case ConnectionFailed:
		return "连不上 AI 服务，请检查网络和服务地址。"
	case ModelNotFound:
		return "找不到这个模型，请去设置 → AI 里检查模型名称。"
	case Canceled:
		return "已取消 AI 请求。"
	default:
		return "AI 服务请求失败，请稍后再试。"
	}
}

func (e *Error) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("%s（HTTP %d）", e.UserMessage(), e.StatusCode)
	}
	return e.UserMessage()
}

// Unwrap exposes only the standard context errors for errors.Is.
func (e *Error) Unwrap() error { return e.cause }

func requestError(err error, status int) *Error {
	e := &Error{Kind: Other, StatusCode: status}
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		e.Kind, e.cause = Canceled, context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		e.Kind, e.cause = Timeout, context.DeadlineExceeded
	case errors.Is(err, errIdle) || (errors.As(err, &network) && network.Timeout()):
		e.Kind = Timeout
	case status == 0 || errors.As(err, &network):
		e.Kind = ConnectionFailed
	}
	return e
}

type errorFields struct {
	Code    json.RawMessage
	Type    string
	Status  string
	Message string
	Details json.RawMessage
}

func providerError(vendor string, status int, body []byte) *Error {
	var envelope struct {
		errorFields
		Error *errorFields
	}
	_ = json.Unmarshal(body, &envelope)
	fields := envelope.errorFields
	if envelope.Error != nil {
		fields = *envelope.Error
	}
	var code string
	if json.Unmarshal(fields.Code, &code) != nil {
		code = string(fields.Code)
	}
	code = strings.ToLower(code)
	var details struct {
		Code string `json:"error_code"`
	}
	_ = json.Unmarshal(fields.Details, &details)
	message := strings.ToLower(fields.Message)
	switch {
	case status == 402 || oneOf(code, "402", "insufficient_quota", "insufficient_balance", "billing_hard_limit_reached", "organization_usage_limit_exceeded", "arrearage", "accountoverdueerror") ||
		(vendor == "zhipu" && code == "1113") || fields.Type == "insufficient_quota" ||
		(vendor == "moonshot" && fields.Type == "exceeded_current_quota_error") ||
		details.Code == "enforced_spend_limit_reached" ||
		containsAny(message, "insufficient balance", "insufficient credits", "credit balance is too low", "account has an overdue balance", "余额不足", "账户欠费"):
		return &Error{Kind: InsufficientBalance, StatusCode: status}
	case status == 401 || status == 403 || oneOf(code, "401", "403", "invalid_api_key") ||
		oneOf(fields.Type, "authentication_error", "permission_error", "invalid_authentication_error", "incorrect_api_key_error", "permission_denied_error") ||
		fields.Status == "PERMISSION_DENIED" ||
		(vendor == "gemini" && strings.Contains(message, "api key not valid")):
		return &Error{Kind: InvalidKey, StatusCode: status}
	case status == 429 || code == "429" || oneOf(fields.Type, "rate_limit_error", "rate_limit_reached_error") ||
		fields.Status == "RESOURCE_EXHAUSTED":
		return &Error{Kind: RateLimited, StatusCode: status}
	case status == 408 || status == 504 || fields.Status == "DEADLINE_EXCEEDED" || fields.Type == "timeout_error":
		return &Error{Kind: Timeout, StatusCode: status}
	case status == 404 || oneOf(code, "404", "model_not_found", "modelnotfound", "invalidendpointormodel.notfound") ||
		(vendor == "zhipu" && code == "1211") ||
		(vendor == "siliconflow" && code == "20012") ||
		oneOf(fields.Type, "not_found_error", "resource_not_found_error") || fields.Status == "NOT_FOUND" ||
		strings.Contains(message, "模型不存在") ||
		(strings.Contains(message, "model") && containsAny(message, "does not exist", "not found")):
		return &Error{Kind: ModelNotFound, StatusCode: status}
	default:
		return &Error{Kind: Other, StatusCode: status}
	}
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func containsAny(value string, fragments ...string) bool {
	for _, fragment := range fragments {
		if strings.Contains(value, fragment) {
			return true
		}
	}
	return false
}
