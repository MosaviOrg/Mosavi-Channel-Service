package res

// Response DTOs related to the system configuration (system_config) (S2S-006/007/008).
// The response envelope reuses res.Result (see common.go); only the data body is defined here.

// SystemConfigData is the global singleton config system_config (S2S-006 read / read back after S2S-007 update).
//
// Corresponds to all fields of system_config in docs/design/table-definitions.md; updatedAt is a 13-digit millisecond timestamp.
type SystemConfigData struct {
	MemberLimit           int   `json:"memberLimit"`
	AdminLimit            int   `json:"adminLimit"`
	SearchMemberThreshold int   `json:"searchMemberThreshold"`
	SearchCreatedDays     int   `json:"searchCreatedDays"`
	TransferExpireMinutes int   `json:"transferExpireMinutes"`
	UpdatedAt             int64 `json:"updatedAt"`
}

// TriggerJobData is the S2S-008 manual background job trigger response data.
//
// job is the triggered jobName; affected is the number of items processed by this job run (e.g. sweep-transfer-expiry
// returns the number flipped to expired); the semantics depend on the job, uniformly "number of items processed in this run".
type TriggerJobData struct {
	Job      string `json:"job"`
	Affected int    `json:"affected"`
}
