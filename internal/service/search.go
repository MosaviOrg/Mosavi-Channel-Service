package service

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

const (
	// searchChannelsKeywordMaxRune is the API-025 keyword rune limit (API maxLength:50;
	// different from searchKeywordMaxRune=80 of API-036/037). searchDefaultPageSize /
	// searchThrottleInterval are reused from member_query.go (same service package, shared by the search family).
	searchChannelsKeywordMaxRune = 50
	searchDefaultPage            = 1
	// Fallback defaults for search thresholds (when reading system_config from the DB fails / the row is missing; consistent with the table column defaults).
	searchMemberThresholdFallback = 100
	searchCreatedDaysFallback     = 7
)

// Search is the aggregate search service (API-025 searchChannels / API-038 searchUnjoinedChannels).
//
// Same search family as API-036/037 (inside MemberQuery): reuses the package-level computeHighlight, xerror.TooManyRequests,
// and the searchThrottleInterval constant; throttling uses the same per-service sync.Map (key pubkey+operation).
type Search struct {
	repo        repo.SearchRepository
	channelRepo repo.ChannelRepository // reads the system_config search thresholds
	throttle    *sync.Map
	Config      model.Env
}

func NewSearchService(r repo.SearchRepository, channelRepo repo.ChannelRepository, cfg model.Env) *Search {
	return &Search{repo: r, channelRepo: channelRepo, throttle: &sync.Map{}, Config: cfg}
}

// SearchChannels API-025: first screen of aggregate search: unjoined public channels, page=1 / pageSize 1-100 (default 20).
func (s *Search) SearchChannels(apiCtx *apicontext.ApiContext, params req.SearchChannelsRequest, callerPubkey string) (*res.SearchChannelsData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	// Parameter validation: keyword is 1-50 runes after trim (empty / all whitespace / too long -> 7400).
	keyword := strings.TrimSpace(params.Keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > searchChannelsKeywordMaxRune {
		logger.Debugf("%s SearchChannels - invalid keyword (empty/too long)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}
	page := params.Page
	if page == 0 {
		page = searchDefaultPage
	}
	// pageSize: nil (not passed) -> default 20; an explicit < 1 / > 100 is already rejected by binding (lifted the fixed 20).
	pageSize := searchDefaultPageSize
	if params.PageSize != nil {
		pageSize = *params.PageSize
	}

	// Throttling: key pubkey+operation (hit -> 7605), same fallback convention as API-036/037.
	if !s.allowSearch(callerPubkey + "|search") {
		return nil, xerror.TooManyRequests
	}

	// hasMore is only needed by API-038 continuation; the 025 response has no pagination meta fields, ignored.
	list, _, err := s.searchUnjoinedCore(apiCtx, keyword, page, pageSize, callerPubkey)
	if err != nil {
		return nil, err
	}
	return &res.SearchChannelsData{
		UnjoinedChannelList: list,
	}, nil
}

// SearchUnjoinedChannels API-038 (load more) continues pulling unjoined public channels (page>=2, scope=unjoined).
// Shares the same retrieval core with API-025 (searchUnjoinedCore -> repo.SearchUnjoinedChannels); only the OFFSET
// differs, so the first screen (025) / continuation (038) have no duplicates and no omissions.
func (s *Search) SearchUnjoinedChannels(apiCtx *apicontext.ApiContext, params req.SearchUnjoinedChannelsRequest, callerPubkey string) (*res.SearchUnjoinedChannelsData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	keyword := strings.TrimSpace(params.Keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > searchChannelsKeywordMaxRune {
		logger.Debugf("%s SearchUnjoinedChannels - invalid keyword (empty/too long)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}
	// The scope enum is only unjoined (already validated by binding; defaults to unjoined; no branching in this phase).
	// page: nil (not passed) -> default 1; an explicit < 1 is already rejected by binding.
	page := searchDefaultPage
	if params.Page != nil {
		page = *params.Page
	}
	// pageSize: same as 025, nil -> default 20; out of range is already rejected by binding.
	pageSize := searchDefaultPageSize
	if params.PageSize != nil {
		pageSize = *params.PageSize
	}

	if !s.allowSearch(callerPubkey + "|search/channels") {
		return nil, xerror.TooManyRequests
	}

	list, hasMore, err := s.searchUnjoinedCore(apiCtx, keyword, page, pageSize, callerPubkey)
	if err != nil {
		return nil, err
	}
	return &res.SearchUnjoinedChannelsData{
		Page:     page,
		PageSize: pageSize,
		HasMore:  hasMore,
		List:     list,
	}, nil
}

// searchUnjoinedCore is the retrieval core shared by API-025/038: read system_config thresholds -> repo search (fetch
// limit+1 to determine hasMore) -> compute name highlight. Returns the matched entries and hasMore, which each operation wraps into
// its own response DTO (025: data.unjoinedChannelList / 038: data.list; the field names differ).
func (s *Search) searchUnjoinedCore(apiCtx *apicontext.ApiContext, keyword string, page, pageSize int, callerPubkey string) ([]res.SearchChannelResult, bool, error) {
	memberThreshold, createdDays := s.searchThresholds(apiCtx)

	rows, err := s.repo.SearchUnjoinedChannels(apiCtx, callerPubkey, keyword, page, pageSize, memberThreshold, createdDays)
	if err != nil {
		return nil, false, xerror.WithCause(xerror.DatabaseExecutionError, err)
	}

	hasMore := len(rows) > pageSize
	if hasMore {
		rows = rows[:pageSize]
	}

	list := make([]res.SearchChannelResult, 0, len(rows))
	for _, row := range rows {
		highlights := []res.SearchHighlight{}
		if hl, ok := computeHighlight("name", row.Name, keyword); ok {
			highlights = append(highlights, hl)
		}
		list = append(list, res.SearchChannelResult{
			ChannelId:         row.ID,
			Name:              row.Name,
			Avatar:            row.AvatarURL,
			MemberCount:       row.MemberCount,
			MatchedHighlights: highlights,
		})
	}
	return list, hasMore, nil
}

// allowSearch is the search throttle gate (same convention as API-036/037: reject if the time since the key's last request is < searchThrottleInterval).
// Per-service sync.Map (no eviction); under concurrency two requests may both pass, which is acceptable as a server-side fallback.
func (s *Search) allowSearch(key string) bool {
	now := time.Now()
	if v, ok := s.throttle.Load(key); ok {
		if last, ok2 := v.(time.Time); ok2 && now.Sub(last) < searchThrottleInterval {
			return false
		}
	}
	s.throttle.Store(key, now)
	return true
}

// searchThresholds reads the system_config search thresholds; once the row is read successfully it is used as is (0 is a valid configuration, meaning
// the threshold is off, with no fallback); defaults (100 / 7, consistent with the table column defaults) apply only when the DB read fails / there is no row.
func (s *Search) searchThresholds(apiCtx *apicontext.ApiContext) (memberThreshold, createdDays int) {
	cfg, err := s.channelRepo.GetSystemConfig(apiCtx)
	if err != nil || cfg == nil {
		return searchMemberThresholdFallback, searchCreatedDaysFallback
	}
	return cfg.SearchMemberThreshold, cfg.SearchCreatedDays
}
