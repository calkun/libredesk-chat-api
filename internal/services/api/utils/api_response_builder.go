package utils

import "libredesk-chat-api/internal/services/api/types"

// NewSuccessResponse builds a SuccessResponse envelope.
func NewSuccessResponse(statusCode int, message string, data any) types.SuccessResponse {
	return types.SuccessResponse{
		StatusCode: statusCode,
		Message:    message,
		Data:       data,
	}
}

// NewErrorResponse builds an ErrorResponse envelope.
func NewErrorResponse(statusCode int, errorCode string, message string) types.ErrorResponse {
	return types.ErrorResponse{
		StatusCode: statusCode,
		ErrorCode:  errorCode,
		Message:    message,
	}
}
