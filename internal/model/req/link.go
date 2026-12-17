package req

// Request DTOs for domain B / top-level interfaces.
//
// Field naming / binding strictly aligned with the API-004 previewByLinkCode API spec.

// PreviewByLinkCodeQuery is the API-004 previewByLinkCode query parameter (GET query).
//
// Only one query parameter, linkCode; min=1 is aligned with the API spec `linkCode.minLength: 1`.
// The prefix guard (linkCode must start with ch_) is handled in the service layer (consistent with the repo-wide convention that business semantic validation lives in the
// service layer), and is not rejected in binding.
type PreviewByLinkCodeQuery struct {
	LinkCode string `form:"linkCode" binding:"required,min=1"`
}
