package service

import (
	"errors"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// prefFakeRepo embeds the PreferenceRepository interface (satisfying all method signatures) and only overrides
// the methods actually reached by the test paths; methods not overridden will not be called.
type prefFakeRepo struct {
	repo.PreferenceRepository
	membershipsErr error
}

func (f *prefFakeRepo) ListMyMembershipsSince(_ *apicontext.ApiContext, _ string, _ int64) ([]modelgorm.ChannelMember, error) {
	return nil, f.membershipsErr
}

// GetMyViewMaxUpdatedAt always succeeds (the cursor query sits at the service entry, before the incremental query,
// and must pass in order to reach the error branch of ListMyMembershipsSince).
func (f *prefFakeRepo) GetMyViewMaxUpdatedAt(_ *apicontext.ApiContext, _ string) (int64, error) {
	return 0, nil
}

// TestMyChannelListDBError corresponds to S2S-002 CASE-020 (DB read failure):
// channel_members SELECT returns an error -> normalized to 7502 DatabaseExecutionError (7502).
// Service-layer mock injection verification (controller-layer error mapping is handled uniformly by response.Error).
func TestMyChannelListDBError(t *testing.T) {
	svc := NewPreferenceService(&prefFakeRepo{membershipsErr: errors.New("select channel_members failed")}, nil, model.Env{})

	_, err := svc.MyChannelList(&apicontext.ApiContext{}, "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51", req.MyChannelListQuery{})
	if !errors.Is(err, xerror.DatabaseExecutionError) {
		t.Fatalf("expected DatabaseExecutionError(7502), got: %v", err)
	}
}
