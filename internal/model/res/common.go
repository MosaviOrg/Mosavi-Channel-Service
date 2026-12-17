package res

// Result is the unified response body envelope.
type Result[T any] struct {
	Code int    `json:"code" validate:"required"`
	Msg  string `json:"msg" validate:"required" example:"success"`
	Data T      `json:"data"`
}

// ListResult is a list-type response.
type ListResult[T any] struct {
	Result[T]
	Size int `json:"size"`
}

// PageResult is a paginated response (with total).
type PageResult[T any] struct {
	Result[T]
	Total int `json:"total"`
}

// PageRequest holds the common fields of paginated requests (for composition by the req layer).
type PageRequest struct {
	Page     int `form:"page" json:"page"`
	PageSize int `form:"pageSize" json:"pageSize"`
}
