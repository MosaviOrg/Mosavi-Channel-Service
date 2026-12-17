// Package push is the transport-layer wrapper for the channel service's call to the push server (the unified mobile push
// egress).
//
// It is only a thin wrapper for outbound HTTP push: the business side holds a *Client and just calls SendMessage,
// and HTTP details (endpoint assembly / timeout / status code judgment) do not leak out. The calling convention is aligned with the engineering
// baseline Mosavi-Group-Service's pushserver.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
)

// pushTimeout is the timeout of a single push HTTP call (aligned with the Group pushserver).
const pushTimeout = 30 * time.Second

// defaultPushMessagePath is the push server DM endpoint used by the channel card private-chat push;
// it goes through handleDM (chatType=1, the recipient is routed by chatId).
// It differs from the transfer push's PushServerPath (extra.pubkey routing endpoint), so it is listed separately.
// When the config PushMessagePath is empty, this default is used as the fallback (following the path management of the profile/eventdeleter clients).
const defaultPushMessagePath = "/pushMessage"

// MessageBody is the push server request body (fields consistent with the Group pushserver).
// Built by the business side (service/push); the transport layer only serializes and delivers.
type MessageBody struct {
	MsgType     int    `json:"msgType"`
	ChatType    int    `json:"chatType"`
	ChatID      string `json:"chatId"`
	ChannelName string `json:"channelName"`
	Username    string `json:"username"`
	Content     string `json:"content"`
	Extra       string `json:"extra"`
	EventID     string `json:"eventId"`
	// Event is the serialized JSON of the DM event carried by the channel card private-chat push;
	// used only by the channel card DM push, left empty for other push types.
	Event      string `json:"event"`
	Members    []any  `json:"members"`
	ShouldRing bool   `json:"shouldRing"`
}

// Client is the push server outbound HTTP facade.
//
// An empty baseURL means "push not configured": SendMessage returns nil directly (silent skip), for
// local dev / test scenarios without a push server, so the business is not blocked.
type Client struct {
	baseURL     string
	pushPath    string
	messagePath string
	httpClient  *http.Client
}

// maxErrorBodyRead bounds how much of an error answer is read (to count its size and reuse the connection).
const maxErrorBodyRead = 64 << 10

// NewClient is wired by fx and built from the push server fields of env.InternalConfig.
func NewClient(env model.Env) *Client {
	baseURL := strings.TrimSpace(env.InternalConfig.PushServerBaseUrl)
	// The debug environment is forcibly treated as push not configured: SendMessage is silently skipped (Enabled()=false),
	// so a local setup without a push server does not have outbound requests slow down / block the business.
	if env.Basic.IsDebug() {
		baseURL = ""
	}
	// When messagePath is empty, the default /pushMessage is used (following the path fallback of the profile/eventdeleter clients).
	messagePath := strings.TrimSpace(env.InternalConfig.PushMessagePath)
	if messagePath == "" {
		messagePath = defaultPushMessagePath
	}
	return &Client{
		baseURL:     baseURL,
		pushPath:    strings.TrimSpace(env.InternalConfig.PushServerPath),
		messagePath: messagePath,
		httpClient:  &http.Client{Timeout: pushTimeout},
	}
}

// Enabled reports whether push is configured (both baseURL and path are non-empty).
func (c *Client) Enabled() bool {
	return c.baseURL != "" && c.pushPath != ""
}

// SendMessage delivers a push to the push server (PushServerPath endpoint; the recipient is routed by the pubkey in body.Extra,
// consistent with the Group transfer).
//
//   - senderPubkey: the sender's public key, written to the HTTP header pubkey.
//   - Not configured (baseURL/path empty): silently skipped and returns nil; a non-2xx response returns an error with the status code and the body size (never the body: it can echo the
//     request, which carries pubkeys and message data).
//
// Synchronous call (includes network I/O); the caller (the service/push implementation) is responsible for making it async to avoid blocking the response.
func (c *Client) SendMessage(ctx context.Context, senderPubkey string, body MessageBody) error {
	if !c.Enabled() {
		// Push not configured: silently skipped (the business is not blocked).
		return nil
	}
	return c.post(ctx, c.pushPath, senderPubkey, body)
}

// SendDMMessage delivers a push to the push server DM endpoint (/pushMessage, handleDM).
//
// Dedicated to the channel card private-chat push: the recipient is routed by body.ChatID
// (chatType=1 handleDM uses chatId as the recipient), different from SendMessage's extra.pubkey routing.
// messagePath is always non-empty (NewClient falls back to the default), so only baseURL decides whether push is configured.
func (c *Client) SendDMMessage(ctx context.Context, senderPubkey string, body MessageBody) error {
	if c.baseURL == "" {
		// Push not configured: silently skipped (the business is not blocked).
		return nil
	}
	return c.post(ctx, c.messagePath, senderPubkey, body)
}

// post delivers body to baseURL+path with header pubkey=senderPubkey; a non-2xx response returns an error.
func (c *Client) post(ctx context.Context, path, senderPubkey string, body MessageBody) error {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("push: marshal body: %w", err)
	}

	fullURL := strings.TrimRight(c.baseURL, "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("push: new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if senderPubkey != "" {
		req.Header.Set("pubkey", senderPubkey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("push: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		// Only the size of the answer: its text can echo the request (pubkeys, message data).
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyRead))
		return fmt.Errorf("push: server returned status %d (%d bytes body)", resp.StatusCode, n)
	}
	return nil
}
