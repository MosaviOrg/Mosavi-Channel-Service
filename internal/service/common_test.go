package service

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// fakeResolver is a ChannelRoleResolver implementation for tests (hand-written stub, avoids a gomock dependency).
type fakeResolver struct {
	channel    *modelgorm.Channel
	channelErr error
	role       *modelgorm.ChannelMemberTrait
	roleErr    error
}

func (f *fakeResolver) GetActiveChannelByIDWithLockTx(_ *gorm.DB, _ string) (*modelgorm.Channel, error) {
	return f.channel, f.channelErr
}

func (f *fakeResolver) GetRoleTraitTx(_ *gorm.DB, _, _ string) (*modelgorm.ChannelMemberTrait, error) {
	return f.role, f.roleErr
}

// traitWithLevel builds a trait row with only trait_level set (the helper only depends on TraitLevel).
func traitWithLevel(level int) *modelgorm.ChannelMemberTrait {
	return &modelgorm.ChannelMemberTrait{TraitLevel: &level, TraitType: "x"}
}

// TestLoadActiveChannelAndRequireRole covers all branches of the helper:
//  1. channel does not exist -> ChannelNotFound (7603)
//  2. GetChannel returns a non-xerror error -> returned as is
//  3. role nil → PermissionDenied (7604)
//  4. role.TraitLevel nil → PermissionDenied
//  5. trait_level > threshold (member calling admin) -> PermissionDenied
//  6. trait_level == threshold (admin calling admin) -> pass
//  7. trait_level < threshold (owner calling admin) -> pass
//  8. admin calling owner-only -> PermissionDenied
//  9. GetRole returns a non-xerror error -> returned as is
func TestLoadActiveChannelAndRequireRole(t *testing.T) {
	apiCtx := &apicontext.ApiContext{}
	channelID := "test_channel"
	pubkey := "test_pubkey"
	testCh := &modelgorm.Channel{ID: channelID}

	dbErr := errors.New("db error")

	cases := []struct {
		name      string
		resolver  *fakeResolver
		threshold int
		wantCh    bool
		wantRole  bool
		wantErr   error
	}{
		{
			name:      "1. channel does not exist -> ChannelNotFound",
			resolver:  &fakeResolver{channel: nil},
			threshold: adminTraitLevel,
			wantErr:   xerror.ChannelNotFound,
		},
		{
			name:      "2. GetChannel returns a non-xerror error -> returned as is",
			resolver:  &fakeResolver{channelErr: dbErr},
			threshold: adminTraitLevel,
			wantErr:   dbErr,
		},
		{
			name:      "3. role nil → PermissionDenied",
			resolver:  &fakeResolver{channel: testCh, role: nil},
			threshold: adminTraitLevel,
			wantErr:   xerror.PermissionDenied,
		},
		{
			name:      "4. role.TraitLevel nil → PermissionDenied",
			resolver:  &fakeResolver{channel: testCh, role: &modelgorm.ChannelMemberTrait{TraitType: "member"}},
			threshold: adminTraitLevel,
			wantErr:   xerror.PermissionDenied,
		},
		{
			name:      "5. trait_level > threshold (member calling admin) -> PermissionDenied",
			resolver:  &fakeResolver{channel: testCh, role: traitWithLevel(memberTraitLevel)},
			threshold: adminTraitLevel,
			wantErr:   xerror.PermissionDenied,
		},
		{
			name:      "6. trait_level == threshold (admin calling admin) -> pass",
			resolver:  &fakeResolver{channel: testCh, role: traitWithLevel(adminTraitLevel)},
			threshold: adminTraitLevel,
			wantCh:    true,
			wantRole:  true,
			wantErr:   nil,
		},
		{
			name:      "7. trait_level < threshold (owner calling admin) -> pass",
			resolver:  &fakeResolver{channel: testCh, role: traitWithLevel(ownerTraitLevel)},
			threshold: adminTraitLevel,
			wantCh:    true,
			wantRole:  true,
			wantErr:   nil,
		},
		{
			name:      "8. admin calling owner-only -> PermissionDenied",
			resolver:  &fakeResolver{channel: testCh, role: traitWithLevel(adminTraitLevel)},
			threshold: ownerTraitLevel,
			wantErr:   xerror.PermissionDenied,
		},
		{
			name:      "9. GetRole returns a non-xerror error -> returned as is",
			resolver:  &fakeResolver{channel: testCh, roleErr: dbErr},
			threshold: adminTraitLevel,
			wantErr:   dbErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch, role, err := LoadActiveChannelAndRequireRole(apiCtx, nil, channelID, pubkey, tc.threshold, tc.resolver)
			if !errors.Is(err, tc.wantErr) && err != tc.wantErr {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantCh && ch == nil {
				t.Errorf("ch = nil, want non-nil")
			}
			if !tc.wantCh && ch != nil {
				t.Errorf("ch = %v, want nil", ch)
			}
			if tc.wantRole && role == nil {
				t.Errorf("role = nil, want non-nil")
			}
			if !tc.wantRole && role != nil {
				t.Errorf("role = %v, want nil", role)
			}
		})
	}
}

func TestStepErr(t *testing.T) {
	if stepErr(nil, "x") != nil {
		t.Error("nil should stay nil")
	}
	if got := stepErr(xerror.ChannelNotFound, "x"); got != xerror.ChannelNotFound {
		t.Errorf("business error changed: %v", got)
	}
	caused := xerror.WithCause(xerror.InternalServerError, errors.New("boom"))
	if got := stepErr(caused, "x"); got != caused {
		t.Errorf("caused business error changed: %v", got)
	}
	raw := errors.New("deadlock detected")
	got := stepErr(raw, "JoinChannel - blacklist query failed")
	if !errors.Is(got, raw) || got.Error() != "JoinChannel - blacklist query failed: deadlock detected" {
		t.Errorf("raw error: %v", got)
	}
	if classifyDBError(got) == got || xerror.IsBusiness(got) {
		t.Error("a wrapped raw error must still be classified as 7502")
	}
}

func TestClassifyDBErrorKeepsCause(t *testing.T) {
	raw := errors.New("deadlock detected")
	got := classifyDBError(raw)
	var e *xerror.Error
	if !errors.As(got, &e) || e != xerror.DatabaseExecutionError || !errors.Is(got, raw) {
		t.Errorf("classifyDBError(raw) = %v", got)
	}
	if classifyDBError(xerror.NotChannelMember) != xerror.NotChannelMember {
		t.Error("business error must pass unchanged")
	}
	caused := xerror.WithCause(xerror.RelayPublishFailed, raw)
	if classifyDBError(caused) != caused {
		t.Error("caused business error must pass unchanged")
	}
}
