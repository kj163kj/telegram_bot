package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"telegram-verify/go-backend/internal/actions"
)

type TokenLoader interface {
	BotToken(context.Context) (string, error)
}

type Client struct {
	baseURL      string
	endpoints    EndpointLoader
	tokens       TokenLoader
	http         *http.Client
	calls        atomic.Uint64
	failures     atomic.Uint64
	rateLimited  atomic.Uint64
	latencyNanos atomic.Uint64
}

// EndpointLoader picks the Bot API server for each request: the base URL of
// a local Bot API server while the bot uses one, or "" for the configured
// (cloud) server. A local server is reached directly, never through the
// Telegram proxy.
type EndpointLoader interface {
	TelegramEndpoint(context.Context) (string, error)
}

// UseEndpoints makes the client ask loader which server to call. Set it
// before the client is shared.
func (c *Client) UseEndpoints(loader EndpointLoader) {
	c.endpoints = loader
}

// BotTokenLoader is kept deliberately small so the client can be used by both
// the API and Bot processes without coupling it to a particular store type.
type BotTokenLoader interface {
	BotToken(context.Context) (string, error)
}

type APIError struct {
	StatusCode  int
	ErrorCode   int
	Description string
	RetryAfter  time.Duration
}

// ErrUnsafeDeadline means no mutation was sent. Retrying the same frozen
// deadline could turn a temporary restriction into a permanent one.
var ErrUnsafeDeadline = errors.New("temporary restriction deadline is no longer safe; manual review required")

func (e *APIError) Error() string {
	return fmt.Sprintf("Telegram API %d: %s", e.ErrorCode, e.Description)
}

func NewClient(baseURL string, tokens TokenLoader, timeout time.Duration) *Client {
	return NewClientWithProxy(baseURL, tokens, timeout, nil)
}

func NewClientWithProxy(baseURL string, tokens TokenLoader, timeout time.Duration, proxyLoader ProxyLoader) *Client {
	transport := &http.Transport{
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 128,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	var roundTripper http.RoundTripper = transport
	if proxyLoader != nil {
		roundTripper = &proxyTransport{loader: proxyLoader, current: transport, direct: transport.Clone()}
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		tokens:  tokens,
		http:    &http.Client{Timeout: timeout, Transport: roundTripper},
	}
}

func (c *Client) Call(ctx context.Context, method string, payload any, result any) error {
	if strings.HasPrefix(method, "get") || method == "answerCallbackQuery" || method == "setWebhook" || method == "deleteWebhook" {
		return c.call(ctx, method, payload, result)
	}
	err := actions.Execute(ctx, method, payload, result, func(frozen json.RawMessage, target any) error { return c.call(ctx, method, frozen, target) }, func(err error) bool {
		var apiErr *APIError
		return errors.As(err, &apiErr) || errors.Is(err, ErrUnsafeDeadline)
	})
	if errors.Is(err, actions.ErrUnknown) {
		frozen, loadErr := actions.FrozenPayload(ctx, method, payload)
		if loadErr != nil {
			return err
		}
		confirmed, lookupErr := c.reconcileMutation(ctx, method, frozen)
		if lookupErr == nil && confirmed {
			return actions.Confirm(ctx, method, payload, true)
		}
	}
	return err
}

func (c *Client) reconcileMutation(ctx context.Context, method string, payload any) (bool, error) {
	if method != "banChatMember" && method != "unbanChatMember" && method != "restrictChatMember" {
		return false, nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false, err
	}
	member, err := c.GetChatMember(ctx, fields["chat_id"], Int64(fields["user_id"]))
	if err != nil {
		return false, err
	}
	state, _ := member["status"].(string)
	switch method {
	case "banChatMember":
		if fields["revoke_messages"] == true {
			return false, nil
		}
		return state == "kicked" && Int64(member["until_date"]) == Int64(fields["until_date"]), nil
	case "unbanChatMember":
		return state == "left", nil
	case "restrictChatMember":
		permissions, ok := fields["permissions"].(map[string]any)
		if !ok {
			return false, nil
		}
		if state == "member" && Int64(fields["until_date"]) == 0 && restoresAllPermissions(permissions) {
			return true, nil
		}
		if state != "restricted" || Int64(member["until_date"]) != Int64(fields["until_date"]) {
			return false, nil
		}
		for field, wanted := range permissions {
			if current, ok := member[field].(bool); !ok || current != wanted {
				return false, nil
			}
		}
		return true, nil
	}
	return false, nil
}

func (c *Client) call(ctx context.Context, method string, payload any, result any) (err error) {
	started := time.Now()
	c.calls.Add(1)
	defer func() {
		c.latencyNanos.Add(uint64(time.Since(started)))
		if err != nil {
			c.failures.Add(1)
			var apiErr *APIError
			if errors.As(err, &apiErr) && (apiErr.ErrorCode == 429 || apiErr.StatusCode == 429) {
				c.rateLimited.Add(1)
			}
		}
	}()
	token, err := c.tokens.BotToken(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	base := c.baseURL
	requestCtx := ctx
	if c.endpoints != nil {
		local, err := c.endpoints.TelegramEndpoint(ctx)
		if err != nil {
			return err
		}
		if local != "" {
			base = strings.TrimRight(local, "/")
			requestCtx = context.WithValue(ctx, directRouteKey{}, true)
		}
	}
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, base+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	// Check the serialized, possibly frozen payload immediately before sending.
	// Leave room for the whole HTTP timeout so the remaining duration cannot
	// cross Telegram's 30-second permanent-restriction boundary in transit.
	if err := validateRestrictionDeadline(method, body, time.Now(), c.http.Timeout); err != nil {
		return err
	}
	response, err := c.http.Do(req)
	if err != nil {
		return redactedTransportError{cause: err, text: strings.ReplaceAll(err.Error(), token, "[redacted]")}
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || !envelope.OK {
		return &APIError{
			StatusCode:  response.StatusCode,
			ErrorCode:   envelope.ErrorCode,
			Description: envelope.Description,
			RetryAfter:  time.Duration(envelope.Parameters.RetryAfter) * time.Second,
		}
	}
	if result != nil && len(envelope.Result) > 0 {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}

func (c *Client) Metrics() map[string]uint64 {
	return map[string]uint64{"calls_total": c.calls.Load(), "failures_total": c.failures.Load(), "rate_limited_total": c.rateLimited.Load(), "latency_nanoseconds_total": c.latencyNanos.Load()}
}

type redactedTransportError struct {
	cause error
	text  string
}

func (e redactedTransportError) Error() string { return e.text }
func (e redactedTransportError) Unwrap() error { return e.cause }

func (c *Client) SendMessage(ctx context.Context, chatID any, text string, extra map[string]any) (map[string]any, error) {
	payload := map[string]any{"chat_id": chatID, "text": text}
	for key, value := range extra {
		payload[key] = value
	}
	var result map[string]any
	if err := c.callResult(ctx, "sendMessage", payload, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Client) DeleteMessage(ctx context.Context, chatID int64, messageID int64) error {
	return c.Call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

func (c *Client) DeleteMessages(ctx context.Context, chatID int64, messageIDs []int64) error {
	return c.Call(ctx, "deleteMessages", map[string]any{"chat_id": chatID, "message_ids": messageIDs}, nil)
}

func (c *Client) Send(ctx context.Context, method string, payload map[string]any, result any) error {
	return c.Call(ctx, method, payload, result)
}

func (c *Client) GetMe(ctx context.Context) (map[string]any, error) {
	var result map[string]any
	err := c.Call(ctx, "getMe", map[string]any{}, &result)
	return result, err
}

func (c *Client) GetChatAdministrators(ctx context.Context, chatID int64) ([]map[string]any, error) {
	var result []map[string]any
	err := c.Call(ctx, "getChatAdministrators", map[string]any{"chat_id": chatID}, &result)
	return result, err
}

func (c *Client) GetChat(ctx context.Context, chatID any) (map[string]any, error) {
	var result map[string]any
	err := c.Call(ctx, "getChat", map[string]any{"chat_id": chatID}, &result)
	return result, err
}

func (c *Client) GetChatMemberRaw(ctx context.Context, chatID any, userID int64) (map[string]any, error) {
	return c.GetChatMember(ctx, chatID, userID)
}

func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string, alert bool) error {
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		payload["text"] = text
	}
	if alert {
		payload["show_alert"] = true
	}
	return c.Call(ctx, "answerCallbackQuery", payload, nil)
}

func (c *Client) SetChatPermissions(ctx context.Context, chatID int64, permissions map[string]any, untilDate *time.Time) error {
	payload := map[string]any{
		"chat_id":                          chatID,
		"permissions":                      permissions,
		"use_independent_chat_permissions": true,
	}
	if untilDate != nil {
		payload["until_date"] = untilDate.Unix()
	}
	return c.Call(ctx, "setChatPermissions", payload, nil)
}

func (c *Client) RestrictChatMember(ctx context.Context, chatID, userID int64, permissions map[string]any, untilDate *time.Time) error {
	payload := map[string]any{"chat_id": chatID, "user_id": userID, "permissions": permissions, "use_independent_chat_permissions": true}
	if untilDate != nil {
		payload["until_date"] = untilDate.Unix()
	}
	return c.Call(ctx, "restrictChatMember", payload, nil)
}

func (c *Client) LeaveChat(ctx context.Context, chatID int64) error {
	return c.Call(ctx, "leaveChat", map[string]any{"chat_id": chatID}, nil)
}

func (c *Client) BanChatMember(ctx context.Context, chatID, userID int64, revoke bool) error {
	return c.BanChatMemberUntil(ctx, chatID, userID, nil, revoke)
}

// ShortestRestriction is the shortest temporary ban or restriction to ask
// this client for. Telegram treats a deadline under 30 seconds away as
// permanent, and validateRestrictionDeadline refuses any deadline the request
// could reach that close to after waiting out the whole HTTP timeout; the few
// extra seconds cover the time between choosing a deadline and sending it.
func (c *Client) ShortestRestriction() time.Duration {
	return 35*time.Second + c.http.Timeout
}

func (c *Client) BanChatMemberUntil(ctx context.Context, chatID, userID int64, untilDate *time.Time, revoke bool) error {
	payload := map[string]any{
		"chat_id": chatID, "user_id": userID, "revoke_messages": revoke,
	}
	if untilDate != nil {
		payload["until_date"] = untilDate.Unix()
	}
	return c.Call(ctx, "banChatMember", payload, nil)
}

func (c *Client) UnbanChatMember(ctx context.Context, chatID, userID int64) error {
	return c.Call(ctx, "unbanChatMember", map[string]any{
		"chat_id": chatID, "user_id": userID, "only_if_banned": true,
	}, nil)
}

func (c *Client) ApproveChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.Call(ctx, "approveChatJoinRequest", map[string]any{"chat_id": chatID, "user_id": userID}, nil)
}

func (c *Client) DeclineChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.Call(ctx, "declineChatJoinRequest", map[string]any{"chat_id": chatID, "user_id": userID}, nil)
}

func (c *Client) GetChatMember(ctx context.Context, chatID any, userID int64) (map[string]any, error) {
	var result map[string]any
	err := c.Call(ctx, "getChatMember", map[string]any{"chat_id": chatID, "user_id": userID}, &result)
	return result, err
}

func (c *Client) IsRetryable(err error) bool {
	if errors.Is(err, ErrUnsafeDeadline) {
		return false
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return true
	}
	return apiErr.ErrorCode == http.StatusTooManyRequests || apiErr.ErrorCode >= 500 || apiErr.StatusCode >= 500
}

func (c *Client) callResult(ctx context.Context, method string, payload any, result any) error {
	err := c.Call(ctx, method, payload, result)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
		return fmt.Errorf("%w (retry after %s)", err, apiErr.RetryAfter)
	}
	return err
}

func Int64(value any) int64 {
	switch item := value.(type) {
	case int64:
		return item
	case int:
		return int64(item)
	case float64:
		return int64(item)
	case json.Number:
		parsed, _ := item.Int64()
		return parsed
	case string:
		parsed, _ := strconv.ParseInt(item, 10, 64)
		return parsed
	default:
		return 0
	}
}
