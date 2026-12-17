// Package profile is the transport-layer wrapper for the channel service's call to the Mosavi-Api-Service internal user profile endpoint (batch fetch by pubkey of
// kind:0 metadata.name).
//
// The username/operatorUsername of gray-text events is not persisted by the server (res.ChannelMember.Name
// is always empty); instead this client calls Mosavi-Api-Service POST /internal/v1/users/profiles
// to resolve them in batch. Best-effort: not configured / failure / miss -> the name defaults to empty, the gray-text event is still sent,
// and the main request is not blocked.
package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

const (
	// profileTimeout is the HTTP timeout for a single profile query. Gray-text events are resolved
	// synchronously on the main request path, so a short timeout is used to avoid slowing down the response.
	profileTimeout = 5 * time.Second
	// defaultProfilesPath is the Mosavi-Api-Service batch query endpoint.
	defaultProfilesPath = "/internal/v1/users/profiles"
	// maxBatch is the maximum number of pubkeys per Mosavi-Api-Service call (consistent with the GetUserProfilesParams validation).
	// A gray-text username only needs the first / operator few pubkeys, so the limit is never actually reached.
	maxBatch = 100
)

// Client is the outbound HTTP facade for the Mosavi-Api-Service internal user profile endpoint.
//
// An empty baseURL means "not configured": ResolveNames returns an empty map directly (silent skip), for local
// dev / test scenarios without Mosavi-Api-Service, so the business is not blocked.
type Client struct {
	baseURL      string
	profilesPath string
	httpClient   *http.Client
}

// profileFailures rate-limits the WARN lines of failed profile lookups (one per request while the profile service
// is unreachable): one WARN per minute with the count held back, the rest at DEBUG.
var profileFailures = log.NewLimiter(time.Minute)

// NewClient is wired by fx and built from the Mosavi-Api-Service fields of env.InternalConfig.
func NewClient(env model.Env) *Client {
	path := strings.TrimSpace(env.InternalConfig.ProfilesPath)
	if path == "" {
		path = defaultProfilesPath
	}
	baseURL := strings.TrimSpace(env.InternalConfig.MossAPIBaseUrl)
	// The debug environment is forcibly treated as not configured: name resolution is silently skipped (Enabled()=false), and the gray-text event
	// username is left empty, so a local setup without Mosavi-Api-Service does not time out synchronously and slow down the main request.
	if env.Basic.IsDebug() {
		baseURL = ""
	}
	return &Client{
		baseURL:      baseURL,
		profilesPath: path,
		httpClient:   &http.Client{Timeout: profileTimeout},
	}
}

// Enabled reports whether user profile resolution is configured (baseURL is non-empty).
func (c *Client) Enabled() bool {
	return c.baseURL != ""
}

// profilesEnvelope is the Mosavi-Api-Service response envelope (standard Result: code/msg/data).
type profilesEnvelope struct {
	Code int          `json:"code"`
	Msg  string       `json:"msg"`
	Data profilesData `json:"data"`
}

type profilesData struct {
	Profiles []profileItem `json:"profiles"`
}

// profileItem is a single item of data.profiles; only the fields needed for username resolution are taken (a pubkey that is not found
// is absent from the array, i.e. its name is missing).
type profileItem struct {
	Pubkey string `json:"pubkey"`
	Name   string `json:"name"`
}

// ResolveNames resolves pubkey->name in batch, best-effort (implements relay.NameResolver).
//
// Never returns an error: when not configured / request failed / non-200 / parse failed, it returns a best-effort result
// (possibly an empty map), and the caller takes an empty name for missing ones. The input pubkeys are deduplicated and empty ones removed, and truncated beyond maxBatch.
// Only hits with a non-empty name are included.
func (c *Client) ResolveNames(ctx context.Context, pubkeys []string) map[string]string {
	out := make(map[string]string)
	if !c.Enabled() || len(pubkeys) == 0 {
		return out
	}

	uniq := dedupNonEmpty(pubkeys)
	if len(uniq) == 0 {
		return out
	}

	bodyBytes, err := json.Marshal(map[string]any{"pubkeys": uniq})
	if err != nil {
		log.Warnf("[PROFILE][MARSHAL] %v", err)
		return out
	}

	fullURL := strings.TrimRight(c.baseURL, "/") + "/" + strings.TrimLeft(c.profilesPath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(bodyBytes))
	if err != nil {
		log.Warnf("[PROFILE][NEW_REQUEST] %v", err)
		return out
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// best-effort: Mosavi-Api-Service unreachable -> name left empty, the gray-text event is still sent.
		profileFailures.Warnf(nil, "[PROFILE][REQUEST] count=%d err=%v", len(uniq), err)
		return out
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		profileFailures.Warnf(nil, "[PROFILE][STATUS] status=%d body_len=%d", resp.StatusCode, len(respBody))
		return out
	}

	var env profilesEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		profileFailures.Warnf(nil, "[PROFILE][DECODE] %v", err)
		return out
	}
	for _, p := range env.Data.Profiles {
		if p.Pubkey != "" && p.Name != "" {
			out[p.Pubkey] = p.Name
		}
	}
	return out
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
