package types

// SuccessResponse is the base envelope returned by successful API responses.
type SuccessResponse struct {
	// StatusCode is the HTTP status code of the response.
	StatusCode int `json:"status_code"`
	// Message is a human readable description of the outcome.
	Message string `json:"message"`
	// Data is the payload returned by the endpoint, if any.
	Data any `json:"data,omitempty"`
}

// ErrorResponse is the base envelope returned by failed API responses.
type ErrorResponse struct {
	// StatusCode is the HTTP status code of the response.
	StatusCode int `json:"status_code"`
	// ErrorCode is a machine readable code identifying the error.
	ErrorCode string `json:"error_code"`
	// Message is a human readable description of the error.
	Message string `json:"message"`
}
