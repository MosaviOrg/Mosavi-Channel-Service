// Package eventdeleter is the transport-layer wrapper for the channel service's call to the Mosavi-Api-Service block-cascade message deletion endpoint
// (POST /internal/v1/events/deletions).
//
// In the execution phase of blocking, deleting the messages the blocked user posted in this channel within the last 24h and issuing kind5
// deletion events is now the responsibility of the user service (Mosavi-Api-Service). The channel service no longer queries
// the relay directly / builds kind5 events, and calls this client instead. Strong consistency: success is returned only when both the Mosavi-Api-Service DB deletion and kind5
// succeed; the channel service uses this to decide the block response (failures map to xerror.RelayPublishFailed).
//
// An empty baseURL means "not configured" (local dev / tests have no Mosavi-Api-Service): skip the call and return nil, so blocking is not blocked.
package eventdeleter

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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

const (
	// deleteTimeout is the HTTP timeout for a single delete call. The call runs synchronously on the main block request path,
	// and Mosavi-Api-Service internally does a relay.event query + multi-relay kind5 publish, so a relatively generous timeout is used.
	deleteTimeout = 10 * time.Second
	// defaultDeletionsPath is the Mosavi-Api-Service block-cascade message deletion endpoint.
	defaultDeletionsPath = "/internal/v1/events/deletions"
	// defaultWindowHours is the lookback window (hours) for cascade message deletion (block message time limit 24h, configurable).
	defaultWindowHours = 24
	// maxBatch is the maximum number of pubkeys per call (consistent with the Mosavi-Api-Service endpoint validation).
	maxBatch = 100
)

// Client is the outbound HTTP facade for the Mosavi-Api-Service block-cascade message deletion endpoint (POST /internal/v1/events/deletions).
type Client struct {
	baseURL       string
	deletionsPath string
	windowHours   int
	httpClient    *http.Client
}

// NewClient is wired by fx and built from the Mosavi-Api-Service fields of env.InternalConfig.
func NewClient(env model.Env) *Client {
	path := strings.TrimSpace(env.InternalConfig.EventDeletionsPath)
	if path == "" {
		path = defaultDeletionsPath
	}
	baseURL := strings.TrimSpace(env.InternalConfig.MossAPIBaseUrl)
	// The debug environment is forcibly treated as not configured: cascade deletion is silently skipped, so a local setup without Mosavi-Api-Service is not slowed down / blocked when blocking.
	if env.Basic.IsDebug() {
		baseURL = ""
	}
	return &Client{
		baseURL:       baseURL,
		deletionsPath: path,
		windowHours:   defaultWindowHours,
		httpClient:    &http.Client{Timeout: deleteTimeout},
	}
}

// Enabled reports whether cascade message deletion is configured (baseURL is non-empty).
func (c *Client) Enabled() bool {
	return c.baseURL != ""
}

type deleteRequest struct {
	ChannelId   string   `json:"channelId"`
	Pubkeys     []string `json:"pubkeys"`
	WindowHours int      `json:"windowHours"`
}

// deleteEnvelope is the Mosavi-Api-Service response envelope (code/msg/data); data's deletedCount/eventIds are not consumed, so omitted.
type deleteEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// DeleteMemberEvents calls POST /internal/v1/events/deletions to delete the messages of pubkeys in channelID within the last windowHours and issue kind5.
//
// Implements relaynotifier.MemberEventDeleter. Not configured (baseURL empty) -> skip and return nil (does not block blocking);
// request failure / non-200 / business code non-zero -> return an error, which the caller maps to xerror.RelayPublishFailed.
func (c *Client) DeleteMemberEvents(ctx context.Context, channelID string, pubkeys []string) error {
	if !c.Enabled() {
		log.Warnf("[EVENT_DELETER][SKIP] Mosavi-Api-Service not configured, skipping cascade message deletion channel=%s authors=%d", channelID, len(pubkeys))
		return nil
	}
	uniq := dedupNonEmpty(pubkeys)
	if len(uniq) == 0 {
		return nil
	}

	bodyBytes, err := json.Marshal(deleteRequest{ChannelId: channelID, Pubkeys: uniq, WindowHours: c.windowHours})
	if err != nil {
		return fmt.Errorf("eventdeleter: marshal request: %w", err)
	}

	fullURL := strings.TrimRight(c.baseURL, "/") + "/" + strings.TrimLeft(c.deletionsPath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("eventdeleter: new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("eventdeleter: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("eventdeleter: status=%d body_len=%d", resp.StatusCode, len(respBody))
	}

	var env deleteEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("eventdeleter: decode response: %w", err)
	}
	if env.Code != 0 {
		return fmt.Errorf("eventdeleter: Mosavi-Api-Service code=%d msg=%s", env.Code, env.Msg)
	}
	return nil
}

// dedupNonEmpty removes empty values and duplicates, preserves order, and truncates beyond maxBatch.
func dedupNonEmpty(pubkeys []string) []string {
	seen := make(map[string]struct{}, len(pubkeys))
	uniq := make([]string, 0, len(pubkeys))
	for _, p := range pubkeys {
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		uniq = append(uniq, p)
		if len(uniq) >= maxBatch {
			break
		}
	}
	return uniq
}
