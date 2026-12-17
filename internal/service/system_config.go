package service

import (
	"errors"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// SystemConfig is the business use case of the system configuration (the system_config singleton) (S2S-006/007).
//
// It lets the CMS read / update global operational thresholds via an internal interface (member limit / admin limit / search thresholds /
// transfer validity period). Single-table reads and writes, no transaction (updates use a single partial UPDATE).
type SystemConfig struct {
	channelRepo repo.ChannelRepository
}

// NewSystemConfigService constructs the SystemConfig service (driven by fx).
func NewSystemConfigService(channelRepo repo.ChannelRepository) *SystemConfig {
	return &SystemConfig{channelRepo: channelRepo}
}

// GetSystemConfig S2S-006: reads all fields of the global system_config.
// If the singleton row is missing (seed/migration guarantees it exists, so this is abnormal) -> 7502.
func (s *SystemConfig) GetSystemConfig(apiCtx *apicontext.ApiContext) (*res.SystemConfigData, error) {
	cfg, err := s.channelRepo.GetSystemConfig(apiCtx)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, err)
	}
	if cfg == nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, errors.New("GetSystemConfig - system_config(id=1) is missing"))
	}
	return toSystemConfigData(cfg), nil
}

// UpdateSystemConfig S2S-007: whole-row PUT, only updating the fields that are passed (non-nil).
// If no field is passed -> no UPDATE is issued, and the current configuration is read back idempotently (updated_at is not refreshed).
func (s *SystemConfig) UpdateSystemConfig(apiCtx *apicontext.ApiContext, params req.UpdateSystemConfigParams) (*res.SystemConfigData, error) {
	fields := map[string]any{}
	if params.MemberLimit != nil {
		fields["member_limit"] = *params.MemberLimit
	}
	if params.AdminLimit != nil {
		fields["admin_limit"] = *params.AdminLimit
	}
	if params.SearchMemberThreshold != nil {
		fields["search_member_threshold"] = *params.SearchMemberThreshold
	}
	if params.SearchCreatedDays != nil {
		fields["search_created_days"] = *params.SearchCreatedDays
	}
	if params.TransferExpireMinutes != nil {
		fields["transfer_expire_minutes"] = *params.TransferExpireMinutes
	}

	// Empty body: no field to update, read back the current configuration idempotently (updated_at is not refreshed).
	if len(fields) == 0 {
		return s.GetSystemConfig(apiCtx)
	}

	cfg, err := s.channelRepo.UpdateSystemConfig(apiCtx, fields)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, err)
	}
	if cfg == nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, errors.New("UpdateSystemConfig - system_config(id=1) is missing"))
	}
	return toSystemConfigData(cfg), nil
}

// toSystemConfigData: gorm row -> response DTO (updatedAt converted to 13-digit milliseconds).
func toSystemConfigData(cfg *modelgorm.SystemConfig) *res.SystemConfigData {
	return &res.SystemConfigData{
		MemberLimit:           cfg.MemberLimit,
		AdminLimit:            cfg.AdminLimit,
		SearchMemberThreshold: cfg.SearchMemberThreshold,
		SearchCreatedDays:     cfg.SearchCreatedDays,
		TransferExpireMinutes: cfg.TransferExpireMinutes,
		UpdatedAt:             cfg.UpdatedAt.UnixMilli(),
	}
}
