// Package apperr is the application error type mirrored from the TypeScript AppError classes.
package apperr

import "net/http"

// Code is a stable machine-readable error identifier.
type Code string

// Codes from common/errors/error-codes.ts. Messages for each situation live at the call site.
const (
	CodeInternalServerError       Code = "INTERNAL_SERVER_ERROR"
	CodeValidationError           Code = "VALIDATION_ERROR"
	CodeNotFound                  Code = "NOT_FOUND"
	CodeUnauthorized              Code = "UNAUTHORIZED"
	CodeForbidden                 Code = "FORBIDDEN"
	CodeConflict                  Code = "CONFLICT"
	CodeBadRequest                Code = "BAD_REQUEST"
	CodeRateLimited               Code = "RATE_LIMITED"
	CodeRouteNotFound             Code = "ROUTE_NOT_FOUND"
	CodeMediaUnavailable          Code = "MEDIA_UNAVAILABLE"
	CodeProfilePictureUnavailable Code = "PROFILE_PICTURE_UNAVAILABLE"
	CodeSessionNotConnected       Code = "SESSION_NOT_CONNECTED"
	CodeSessionNotEnabled         Code = "SESSION_NOT_ENABLED"
	CodeStorageUnavailable        Code = "STORAGE_UNAVAILABLE"
	CodePayloadTooLarge           Code = "PAYLOAD_TOO_LARGE"
	CodeRequestTimeout            Code = "REQUEST_TIMEOUT"
	CodeUnsupportedMediaType      Code = "UNSUPPORTED_MEDIA_TYPE"
	CodeRangeNotSatisfiable       Code = "RANGE_NOT_SATISFIABLE"
	CodeAmbiguousMessageID        Code = "AMBIGUOUS_MESSAGE_ID"
	CodeContactIdentityConflict   Code = "CONTACT_IDENTITY_CONFLICT"
	CodeMessageNotEditable        Code = "MESSAGE_NOT_EDITABLE"
	CodeMessageEditFailed         Code = "MESSAGE_EDIT_FAILED"
)

// Issue is one zod-shaped validation problem.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Code    string `json:"code"`
}

// Error is a handled failure. Cause is logged and never serialized.
type Error struct {
	Status  int
	Code    Code
	Message string
	Issues  []Issue
	Cause   error
	Headers http.Header
}

// Error returns the user-facing message.
func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return string(e.Code)
}

// Unwrap returns the wrapped cause.
func (e *Error) Unwrap() error { return e.Cause }

// New builds an error for codes that have no dedicated constructor.
func New(status int, code Code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// BadRequest is 400 BAD_REQUEST. An empty message uses the TypeScript default.
func BadRequest(message string) *Error {
	if message == "" {
		message = "Invalid request"
	}
	return New(http.StatusBadRequest, CodeBadRequest, message)
}

// Validation is 400 VALIDATION_ERROR. An empty message uses the TypeScript default.
func Validation(message string) *Error {
	if message == "" {
		message = "Invalid data"
	}
	return New(http.StatusBadRequest, CodeValidationError, message)
}

// Unauthorized is 401 UNAUTHORIZED.
func Unauthorized(message string) *Error {
	if message == "" {
		message = "Unauthorized"
	}
	return New(http.StatusUnauthorized, CodeUnauthorized, message)
}

// Forbidden is 403 FORBIDDEN.
func Forbidden(message string) *Error {
	if message == "" {
		message = "Forbidden"
	}
	return New(http.StatusForbidden, CodeForbidden, message)
}

// NotFound is 404 NOT_FOUND.
func NotFound(message string) *Error {
	if message == "" {
		message = "Resource not found"
	}
	return New(http.StatusNotFound, CodeNotFound, message)
}

// Conflict is 409 CONFLICT.
func Conflict(message string) *Error {
	if message == "" {
		message = "Conflict"
	}
	return New(http.StatusConflict, CodeConflict, message)
}

// RateLimited is 429 RATE_LIMITED.
func RateLimited(message string) *Error {
	if message == "" {
		message = "Too many requests"
	}
	return New(http.StatusTooManyRequests, CodeRateLimited, message)
}

// RangeNotSatisfiable is 416 RANGE_NOT_SATISFIABLE and sets Content-Range.
func RangeNotSatisfiable(size int64) *Error {
	h := make(http.Header)
	h.Set("Content-Range", "bytes */"+itoa(size))
	return &Error{
		Status:  http.StatusRequestedRangeNotSatisfiable,
		Code:    CodeRangeNotSatisfiable,
		Message: "Invalid byte range",
		Headers: h,
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
