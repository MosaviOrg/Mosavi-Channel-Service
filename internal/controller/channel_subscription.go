package controller

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/MosaviOrg/Mosavi-Go-Common/channelwatch"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
)

// ChannelSubscription is the internal continuous subscription entry point.
type ChannelSubscription struct {
	fx.In
	Manager *subscription.Manager
	Route   *gin.RouterGroup `name:"internal-api-v1"`
}

// RegisterChannelSubscription registers the single subscription API.
func RegisterChannelSubscription(c ChannelSubscription) {
	c.Route.POST(constants.RouteInternalChannelSubscriptionWatch, c.Watch)
}

// Watch returns complete NDJSON subscription frames; canceling the HTTP request releases the observer.
// Streaming API exception: errors are expressed with real HTTP statuses before the response starts, and the body keeps the existing error envelope.
// @Summary Observe the current user's channel subscriptions
// @Tags ChannelSubscriptions
// @Accept json
// @Produce application/x-ndjson
// @Param request body channelwatch.Request true "pubkey and subId of the authenticated connection"
// @Success 200 {object} channelwatch.Record "Outputs ready/frame/heartbeat/end line by line"
// @Failure 400 {object} map[string]interface{} "Invalid input, do not retry"
// @Failure 422 {object} map[string]interface{} "Channel set exceeds the protocol's single-line limit, do not retry"
// @Failure 429 {object} map[string]interface{} "Instance or per-user subscription capacity is full"
// @Failure 503 {object} map[string]interface{} "Query failed, the service stopped the stream, or the subscription capability is disabled"
// @Router /internal/v1/channel-subscriptions/watch [post]
func (c ChannelSubscription) Watch(g *gin.Context) { c.ServeHTTP(g.Writer, g.Request) }

// ServeHTTP is reused by real HTTP contract tests; the business set is computed in the Manager.
func (c ChannelSubscription) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	logger := log.WithTraceIds(r.Header.Get(constants.HeaderTraceID), r.Header.Get(constants.HeaderRootTraceID))
	var request channelwatch.Request
	var extra any
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&request) != nil || request.Validate() != nil || dec.Decode(&extra) != io.EOF {
		watchError(w, http.StatusBadRequest, xerror.RequestParamsValidateError)
		return
	}
	o, err := c.Manager.Subscribe(request.Pubkey)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, subscription.ErrCapacity) {
			status = http.StatusTooManyRequests
		}
		watchError(w, status, xerror.InternalServerError)
		return
	}
	defer o.Close()
	initial := time.NewTimer(channelwatch.ReadyTimeout)
	defer initial.Stop()
	var snapshot subscription.Snapshot
	select {
	case snapshot = <-o.Updates:
	case <-r.Context().Done():
		return
	case <-o.Done:
		watchError(w, http.StatusServiceUnavailable, xerror.InternalServerError)
		return
	case <-initial.C:
		watchError(w, http.StatusServiceUnavailable, xerror.InternalServerError)
		return
	}
	if snapshot.Err != nil {
		watchError(w, http.StatusServiceUnavailable, xerror.InternalServerError)
		return
	}
	first, err := subscription.Record(request.SubID, snapshot.Channels, true)
	if err != nil {
		// Set exceeds the protocol's single-line limit: do not truncate, and do not let the gateway retry endlessly and hit the primary DB.
		watchError(w, http.StatusUnprocessableEntity, xerror.InternalServerError)
		return
	}
	w.Header().Set("Content-Type", channelwatch.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	write := func(data []byte) error {
		if e := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); e != nil && !errors.Is(e, http.ErrNotSupported) {
			return e
		}
		if _, e := w.Write(data); e != nil {
			return e
		}
		return rc.Flush()
	}
	send := func(record channelwatch.Record) error {
		data, e := channelwatch.Encode(record)
		if e != nil {
			return e
		}
		return write(data)
	}
	end := func(reason string, permanent bool) {
		c.Manager.Ended(reason)
		if err := send(channelwatch.Record{Data: channelwatch.Data{Type: channelwatch.End, Reason: reason, Permanent: permanent}}); err != nil {
			logger.Debugf("%s Watch - failed to write end reason=%s (client gone): %v", constants.LogPrefixController, reason, err)
		}
	}
	if write(first) != nil {
		return
	}
	heartbeat := time.NewTicker(channelwatch.HeartbeatInterval)
	defer heartbeat.Stop()
	fresh := time.NewTimer(time.Until(snapshot.VerifiedAt.Add(c.Manager.Freshness())))
	defer fresh.Stop()
	verifiedAt := snapshot.VerifiedAt
	last := snapshot.Channels
	for {
		select {
		case <-r.Context().Done():
			return
		case <-o.Done:
			end(channelwatch.ReasonServerDraining, false)
			return
		case <-fresh.C:
			// On query failure the manager keeps the old state and retries; it only ends here once the freshness budget is exceeded.
			end(channelwatch.ReasonSourceUnavailable, false)
			return
		case <-heartbeat.C:
			if time.Since(verifiedAt) >= c.Manager.Freshness() {
				end(channelwatch.ReasonSourceUnavailable, false)
				return
			}
			if send(channelwatch.Record{Data: channelwatch.Data{Type: channelwatch.Heartbeat}}) != nil {
				return
			}
		case snapshot = <-o.Updates:
			if time.Since(snapshot.VerifiedAt) >= c.Manager.Freshness() {
				end(channelwatch.ReasonSourceUnavailable, false)
				return
			}
			verifiedAt = snapshot.VerifiedAt
			fresh.Reset(time.Until(snapshot.VerifiedAt.Add(c.Manager.Freshness())))
			if slices.Equal(last, snapshot.Channels) {
				continue
			}
			data, e := subscription.Record(request.SubID, snapshot.Channels, false)
			if e != nil {
				// Do not truncate when exceeding the single-line limit, and do not let the gateway retry endlessly and hit the primary DB.
				end(channelwatch.ReasonCapacityExceeded, true)
				return
			}
			if write(data) != nil {
				return
			}
			last = snapshot.Channels
		}
	}
}

// watchError uses real HTTP statuses only for the streaming API before the response starts; the body keeps the existing error envelope and business codes.
func watchError(w http.ResponseWriter, status int, e *xerror.Error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(res.Result[any]{Code: e.Code, Msg: e.Msg, Data: map[string]any{}}); err != nil {
		log.Debugf("%s watchError - failed to write error response (client gone): %v", constants.LogPrefixController, err)
	}
}
