package req

// UpdateSystemConfigParams is the system_config update request body (S2S-007).
//
// Whole-row PUT, all fields optional: *int pointers distinguish "omitted nil -> the column is not updated" from "zero value passed".
// The lower bound of each field is in binding: transferExpireMinutes has a lower bound of 1 (<=0 expiry is forbidden);
// memberLimit / adminLimit have a lower bound of 1; the search thresholds allow 0 (meaning unlimited).
type UpdateSystemConfigParams struct {
	MemberLimit           *int `json:"memberLimit" binding:"omitempty,min=1" validate:"omitempty,min=1"`
	AdminLimit            *int `json:"adminLimit" binding:"omitempty,min=1" validate:"omitempty,min=1"`
	SearchMemberThreshold *int `json:"searchMemberThreshold" binding:"omitempty,min=0" validate:"omitempty,min=0"`
	SearchCreatedDays     *int `json:"searchCreatedDays" binding:"omitempty,min=0" validate:"omitempty,min=0"`
	TransferExpireMinutes *int `json:"transferExpireMinutes" binding:"omitempty,min=1" validate:"omitempty,min=1"`
}
