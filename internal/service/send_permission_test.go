package service

import (
	"errors"
	"testing"
	"time"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// The fakes below embed the corresponding repo interfaces (satisfying all method signatures) and only override the methods
// actually called by CheckSendPermission; methods that are not overridden are never reached in the test paths.

type spFakeMQRepo struct {
	repo.MemberQueryRepository
	muted    bool
	mutedErr error
	role     string
	roleErr  error
}

func (f *spFakeMQRepo) IsMuted(_ *apicontext.ApiContext, _, _ string) (bool, error) {
	return f.muted, f.mutedErr
}
func (f *spFakeMQRepo) GetMemberRole(_ *apicontext.ApiContext, _, _ string) (string, error) {
	return f.role, f.roleErr
}

type spFakeMemberRepo struct {
	repo.MemberRepository
	blacklisted bool
	blErr       error
	member      *modelgorm.ChannelMember
	memberErr   error
}

func (f *spFakeMemberRepo) IsBlacklisted(_ *apicontext.ApiContext, _, _ string) (bool, error) {
	return f.blacklisted, f.blErr
}
func (f *spFakeMemberRepo) GetMember(_ *apicontext.ApiContext, _, _ string) (*modelgorm.ChannelMember, error) {
	return f.member, f.memberErr
}

type spFakeChannelRepo struct {
	repo.ChannelRepository
	channel    *modelgorm.Channel
	channelErr error
}

func (f *spFakeChannelRepo) GetActiveChannelByID(_ *apicontext.ApiContext, _ string) (*modelgorm.Channel, error) {
	return f.channel, f.channelErr
}

// activeChannel returns an active channel (the all-muted state can be specified).
func activeChannel(muteAll bool) *modelgorm.Channel {
	return &modelgorm.Channel{ID: "ch", IsMuted: muteAll}
}

// activeMember / leftMember build member rows (nil=never joined; non-empty LeftAt=left).
func activeMember() *modelgorm.ChannelMember { return &modelgorm.ChannelMember{} }
func leftMember() *modelgorm.ChannelMember {
	t := time.Now()
	return &modelgorm.ChannelMember{LeftAt: &t}
}

// TestCheckSendPermission covers the 6 send validation scenarios + the owner/admin all-muted exemption
// + precise reasons (left vs never joined vs blocked) + rejection priority.
func TestCheckSendPermission(t *testing.T) {
	apiCtx := &apicontext.ApiContext{}

	cases := []struct {
		name        string
		mq          *spFakeMQRepo
		m           *spFakeMemberRepo
		ch          *spFakeChannelRepo
		wantAllowed bool
		wantReason  string
	}{
		{
			name:        "scenario 1 never joined -> not a channel member",
			mq:          &spFakeMQRepo{},
			m:           &spFakeMemberRepo{member: nil},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: false,
			wantReason:  SendDenyNotMember,
		},
		{
			name:        "scenario 2 left/removed -> left the channel",
			mq:          &spFakeMQRepo{},
			m:           &spFakeMemberRepo{member: leftMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: false,
			wantReason:  SendDenyLeft,
		},
		{
			name:        "scenario 3 blocked -> blacklisted",
			mq:          &spFakeMQRepo{},
			m:           &spFakeMemberRepo{blacklisted: true},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: false,
			wantReason:  SendDenyBlacklisted,
		},
		{
			name:        "rejection priority: blocked + left -> blacklisted first",
			mq:          &spFakeMQRepo{},
			m:           &spFakeMemberRepo{blacklisted: true, member: leftMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: false,
			wantReason:  SendDenyBlacklisted,
		},
		{
			name:        "scenario 4 channel dissolved -> channel dissolved",
			mq:          &spFakeMQRepo{},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: nil},
			wantAllowed: false,
			wantReason:  SendDenyDissolved,
		},
		{
			name:        "scenario 6 individually muted -> muted",
			mq:          &spFakeMQRepo{muted: true},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: false,
			wantReason:  SendDenyMuted,
		},
		{
			name:        "scenario 5 all muted, regular member -> all members muted",
			mq:          &spFakeMQRepo{role: "member"},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(true)},
			wantAllowed: false,
			wantReason:  SendDenyAllMuted,
		},
		{
			name:        "scenario 5 all muted, owner exempt -> allowed",
			mq:          &spFakeMQRepo{role: "owner"},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(true)},
			wantAllowed: true,
			wantReason:  "",
		},
		{
			name:        "scenario 5 all muted, admin exempt -> allowed",
			mq:          &spFakeMQRepo{role: "admin"},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(true)},
			wantAllowed: true,
			wantReason:  "",
		},
		{
			name:        "all checks pass (active member, not blocked, channel normal, not muted) -> allowed",
			mq:          &spFakeMQRepo{role: "member"},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(false)},
			wantAllowed: true,
			wantReason:  "",
		},
		{
			name:        "individual mute takes priority over all-muted: an individually muted owner is still rejected",
			mq:          &spFakeMQRepo{muted: true, role: "owner"},
			m:           &spFakeMemberRepo{member: activeMember()},
			ch:          &spFakeChannelRepo{channel: activeChannel(true)},
			wantAllowed: false,
			wantReason:  SendDenyMuted,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewSendPermissionService(tc.mq, tc.m, tc.ch)
			allowed, reason, err := svc.CheckSendPermission(apiCtx, "ch", "pk")
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if allowed != tc.wantAllowed || reason != tc.wantReason {
				t.Errorf("got (allowed=%v, reason=%q), want (allowed=%v, reason=%q)",
					allowed, reason, tc.wantAllowed, tc.wantReason)
			}
		})
	}
}

// TestCheckSendPermission_RepoError verifies that repo errors are propagated as is (the caller handles them as SE).
func TestCheckSendPermission_RepoError(t *testing.T) {
	apiCtx := &apicontext.ApiContext{}
	dbErr := errors.New("db error")

	svc := NewSendPermissionService(
		&spFakeMQRepo{},
		&spFakeMemberRepo{blErr: dbErr},
		&spFakeChannelRepo{},
	)
	if _, _, err := svc.CheckSendPermission(apiCtx, "ch", "pk"); !errors.Is(err, dbErr) {
		t.Errorf("want dbErr, got %v", err)
	}
}
